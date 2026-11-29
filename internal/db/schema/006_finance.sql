-- +goose Up
CREATE SCHEMA IF NOT EXISTS payments;
CREATE SCHEMA IF NOT EXISTS wallet;

CREATE TYPE payments.payment_status AS ENUM ('pending', 'paid', 'failed', 'refunded', 'disputed');
CREATE TYPE payments.payment_provider AS ENUM ('paychangu', 'mobile_money', 'bank_transfer', 'cash', 'wallet');
CREATE TYPE payments.transaction_type AS ENUM ('credit', 'debit');
CREATE TYPE payments.invoice_status AS ENUM ('unpaid', 'paid', 'partial', 'void', 'overdue');
CREATE TYPE payments.source_type AS ENUM (
    'booking', 'recurring_plan', 'async_tier', 'group_session', 'refund_debt', 'generic'
);
CREATE TYPE wallet.withdrawal_status AS ENUM ('pending', 'completed', 'failed');
CREATE TYPE wallet.payout_provider AS ENUM ('paychangu', 'mobile_money', 'bank_transfer', 'cash');
CREATE TYPE wallet.escrow_status AS ENUM ('pending', 'released', 'cancelled');

CREATE TABLE payments.invoices (
    invoice_id      UUID DEFAULT uuidv7(),
    user_id         UUID NOT NULL REFERENCES identity.users(user_id),
    source_type     payments.source_type NOT NULL,
    source_id       UUID NOT NULL,

    invoice_number  VARCHAR(50) NOT NULL,
    description     TEXT NOT NULL,

    currency        CHAR(3) NOT NULL DEFAULT 'MWK',
    total_amount    NUMERIC(12, 2) NOT NULL CHECK (total_amount >= 0),
    paid_amount     NUMERIC(12, 2) DEFAULT 0,
    status          payments.invoice_status NOT NULL DEFAULT 'unpaid',
    is_settled      BOOLEAN NOT NULL DEFAULT FALSE,

    due_date        TIMESTAMPTZ NOT NULL,
    paid_at         TIMESTAMPTZ,
    metadata        JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT invoice_paid_not_exceed CHECK (paid_amount <= total_amount),

    PRIMARY KEY (created_at, invoice_id)
) PARTITION BY RANGE (created_at);

CREATE INDEX idx_invoices_user_id ON payments.invoices(user_id);
CREATE INDEX idx_invoices_status ON payments.invoices(status);
CREATE INDEX idx_invoices_due_date_unpaid ON payments.invoices(due_date) WHERE status IN ('unpaid', 'partial');
CREATE INDEX idx_invoices_source_lookup ON payments.invoices (source_type, source_id);
CREATE INDEX idx_invoices_overdue_pruning_helper
    ON payments.invoices (created_at, due_date)
    INCLUDE (source_id)
WHERE status IN ('unpaid', 'partial')
  AND source_type IN ('recurring_plan', 'async_tier', 'group_session');

CREATE TABLE payments.transactions (
    transaction_id      UUID DEFAULT uuidv7(),
    invoice_id          UUID NOT NULL,
    payer_id            UUID NOT NULL,
    beneficiary_id      UUID,

    provider            payments.payment_provider NOT NULL,
    provider_ref        VARCHAR(100),

    currency            CHAR(3) NOT NULL DEFAULT 'MWK',
    original_amount     NUMERIC(12, 2),
    original_currency   CHAR(3),
    exchange_rate       NUMERIC(10, 4),

    amount              NUMERIC(12, 2) NOT NULL CHECK (amount > 0),
    platform_fee        NUMERIC(12, 2) NOT NULL DEFAULT 0,
    net_amount          NUMERIC(12, 2) GENERATED ALWAYS AS (amount - platform_fee) STORED,

    source_type         payments.source_type NOT NULL,
    source_id           UUID NOT NULL,
    status              payments.payment_status NOT NULL DEFAULT 'pending',

    provider_metadata   JSONB DEFAULT '{}'::jsonb,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (created_at, transaction_id)
) PARTITION BY RANGE (created_at);

CREATE INDEX idx_payments_provider_ref ON payments.transactions(provider_ref);
CREATE INDEX idx_payments_invoice ON payments.transactions(invoice_id);
CREATE INDEX idx_payments_source ON payments.transactions(source_type, source_id);
CREATE INDEX idx_payments_provider_ref_trgm ON payments.transactions USING gin (provider_ref gin_trgm_ops);

CREATE TABLE payments.track_payments (
    charge_id           VARCHAR(50) PRIMARY KEY,
    payment_provider    payments.payment_provider,
    invoice_id          UUID NOT NULL,
    invoice_created_at  TIMESTAMPTZ NOT NULL,
    created_at          TIMESTAMPTZ DEFAULT CURRENT_TIMESTAMP,
    expires_at          TIMESTAMPTZ
);

CREATE INDEX idx_track_payments_created_at ON payments.track_payments(created_at) WHERE expires_at IS NULL;
CREATE INDEX idx_track_payments_expires_at ON payments.track_payments(expires_at);

CREATE TABLE wallet.accounts (
    user_id             UUID PRIMARY KEY REFERENCES identity.users(user_id) ON DELETE CASCADE,
    currency            CHAR(3) NOT NULL DEFAULT 'MWK',
    locked_balance      NUMERIC(12, 2) NOT NULL DEFAULT 0 CHECK (locked_balance >= 0),
    available_balance   NUMERIC(12, 2) NOT NULL DEFAULT 0 CHECK (available_balance >= 0),
    pending_balance     NUMERIC(12, 2) NOT NULL DEFAULT 0 CHECK (pending_balance >= 0),
    is_frozen           BOOLEAN NOT NULL DEFAULT FALSE,
    version             INTEGER NOT NULL DEFAULT 1,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
) WITH (fillfactor = 80);

CREATE TABLE payments.refunds (
    refund_id       UUID PRIMARY KEY DEFAULT uuidv7(),
    transaction_id  UUID NOT NULL,
    amount          NUMERIC(12, 2) NOT NULL CHECK (amount > 0),
    reason          TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now()
) WITH (fillfactor = 80);

CREATE INDEX idx_refunds_tx ON payments.refunds(transaction_id);

CREATE TABLE wallet.escrow_holds (
    hold_id         UUID PRIMARY KEY DEFAULT uuidv7(),
    user_id         UUID NOT NULL REFERENCES wallet.accounts(user_id) ON DELETE CASCADE,
    transaction_id  UUID NOT NULL,
    source_type     payments.source_type,
    source_id       UUID,
    amount          NUMERIC(12, 2) NOT NULL CHECK (amount > 0),
    release_at      TIMESTAMPTZ NOT NULL,
    status          wallet.escrow_status NOT NULL DEFAULT 'pending',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_escrow_holds_release ON wallet.escrow_holds(release_at) WHERE status = 'pending';
CREATE INDEX idx_escrow_holds_source ON wallet.escrow_holds(source_type, source_id) WHERE status = 'pending';
CREATE INDEX idx_escrow_holds_cleanup ON wallet.escrow_holds(updated_at) WHERE status = 'released';

CREATE TABLE wallet.ledger (
    entry_id        UUID DEFAULT uuidv7(),
    account_id      UUID NOT NULL REFERENCES wallet.accounts(user_id),
    transaction_id  UUID,
    description     TEXT NOT NULL,
    type            payments.transaction_type NOT NULL,
    amount          NUMERIC(12, 2) NOT NULL CHECK (amount > 0),
    balance_after   NUMERIC(12, 2) NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (created_at, entry_id)
) PARTITION BY RANGE (created_at);

CREATE INDEX idx_wallet_ledger_created_brin ON wallet.ledger USING BRIN (created_at);

CREATE TABLE wallet.withdrawals (
    withdrawal_id           UUID PRIMARY KEY DEFAULT uuidv7(),
    user_id                 UUID NOT NULL REFERENCES wallet.accounts(user_id),
    amount                  NUMERIC(12, 2) NOT NULL CHECK (amount > 0),
    currency                CHAR(3) NOT NULL DEFAULT 'MWK',
    destination_account     TEXT NOT NULL,
    masked_destination      VARCHAR(30) NOT NULL,
    destination_provider    wallet.payout_provider NOT NULL,
    status                  wallet.withdrawal_status NOT NULL DEFAULT 'pending',
    provider_ref            VARCHAR(100) UNIQUE,
    provider_metadata       JSONB DEFAULT '{}'::jsonb,
    failure_reason          TEXT,
    external_processed_at   TIMESTAMPTZ,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_withdrawals_user_id ON wallet.withdrawals(user_id);
CREATE INDEX idx_withdrawals_provider_ref ON wallet.withdrawals(provider_ref);
CREATE INDEX idx_withdrawals_stale_tracker ON wallet.withdrawals (created_at) WHERE status = 'pending';
CREATE INDEX idx_withdrawals_dest_acc_trgm ON wallet.withdrawals USING gin (masked_destination gin_trgm_ops);

CREATE TABLE payments.invoices_default PARTITION OF payments.invoices DEFAULT;
CREATE TABLE payments.transactions_default PARTITION OF payments.transactions DEFAULT;
CREATE TABLE wallet.ledger_default PARTITION OF wallet.ledger DEFAULT;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION wallet.process_payment_success()
RETURNS trigger AS $$
---
-- Name: wallet.process_payment_success()
-- Type: Trigger Function
-- Description: Intercepts updates or inserts on payments.transactions. When a transaction
--              transitions to 'paid', it safely updates the related invoice, manages the
--              payer's locked balance/subscriptions, handles debt repayments, and routes
--              funds into the beneficiary's escrow holding queue.
---
DECLARE
    inv_total           NUMERIC;
    inv_paid            NUMERIC;
    inv_status          payments.invoice_status;
    v_escrow_days       INTEGER;
    v_bal               NUMERIC;
    v_remaining_debts   INTEGER;
BEGIN
    IF NEW.status = 'paid' AND COALESCE(OLD.status, 'pending') != 'paid' THEN
        SELECT total_amount, paid_amount INTO inv_total, inv_paid
        FROM payments.invoices WHERE invoice_id = NEW.invoice_id FOR UPDATE;

        IF NOT FOUND THEN
            RAISE EXCEPTION 'INVOICE_NOT_FOUND: %', NEW.invoice_id;
        END IF;

        IF (inv_paid + NEW.amount) >= inv_total THEN
            inv_status := 'paid';
        ELSE
            inv_status := 'partial';
        END IF;

        UPDATE payments.invoices
        SET paid_amount = paid_amount + NEW.amount,
            updated_at = now(),
            status = inv_status,
            paid_at = CASE WHEN inv_status = 'paid' THEN now() ELSE paid_at END
        WHERE invoice_id = NEW.invoice_id;

        IF NEW.source_type = 'booking'::payments.source_type THEN
            INSERT INTO wallet.accounts (user_id, available_balance, pending_balance, locked_balance)
            VALUES (NEW.payer_id, 0, 0, NEW.amount)
            ON CONFLICT (user_id) DO UPDATE
            SET locked_balance = wallet.accounts.locked_balance + EXCLUDED.locked_balance,
                version = wallet.accounts.version + 1,
                updated_at = now()
            RETURNING available_balance INTO v_bal;

            INSERT INTO wallet.ledger (account_id, transaction_id, description, type, amount, balance_after)
            VALUES (NEW.payer_id, NEW.transaction_id, 'Funds locked for session', 'credit', NEW.amount, v_bal);

        ELSIF NEW.source_type IN (
            'recurring_plan'::payments.source_type,
            'async_tier'::payments.source_type,
            'group_session'::payments.source_type
        ) THEN
            INSERT INTO wallet.accounts (user_id, available_balance, pending_balance, locked_balance)
            VALUES (NEW.payer_id, 0, 0, NEW.amount)
            ON CONFLICT (user_id) DO UPDATE
            SET locked_balance = wallet.accounts.locked_balance + EXCLUDED.locked_balance,
                version = wallet.accounts.version + 1,
                updated_at = now()
            RETURNING available_balance INTO v_bal;

            INSERT INTO wallet.ledger (account_id, transaction_id, description, type, amount, balance_after)
            VALUES (NEW.payer_id, NEW.transaction_id, 'Care subscription locked', 'credit', NEW.amount, v_bal);

        ELSIF NEW.source_type = 'refund_debt'::payments.source_type THEN
            IF inv_status = 'paid' THEN
                SELECT COUNT(*) INTO v_remaining_debts
                FROM payments.invoices
                WHERE user_id = NEW.payer_id
                  AND source_type = 'refund_debt'
                  AND status != 'paid'
                  AND invoice_id != NEW.invoice_id;

                IF v_remaining_debts = 0 THEN
                    UPDATE wallet.accounts
                    SET is_frozen = FALSE,
                        updated_at = now(),
                        version = version + 1
                    WHERE user_id = NEW.payer_id;
                END IF;
            END IF;

            SELECT available_balance INTO v_bal
            FROM wallet.accounts
            WHERE user_id = NEW.payer_id;

            INSERT INTO wallet.ledger (account_id, transaction_id, description, type, amount, balance_after)
            VALUES (NEW.payer_id, NEW.transaction_id, 'Debt Repayment Settle', 'debit', NEW.amount, v_bal);

        ELSIF NEW.beneficiary_id IS NOT NULL THEN
            SELECT escrow_days INTO v_escrow_days FROM system.system_settings WHERE sys_id = TRUE;

            INSERT INTO wallet.accounts (user_id, available_balance, pending_balance, locked_balance)
            VALUES (NEW.beneficiary_id, 0, NEW.net_amount, 0)
            ON CONFLICT (user_id) DO UPDATE
            SET pending_balance = wallet.accounts.pending_balance + EXCLUDED.pending_balance,
                version = wallet.accounts.version + 1,
                updated_at = now()
            RETURNING available_balance INTO v_bal;

            INSERT INTO wallet.escrow_holds (user_id, transaction_id, source_type, source_id, amount, release_at)
            VALUES (
                NEW.beneficiary_id, NEW.transaction_id, NEW.source_type, NEW.source_id,
                NEW.net_amount, now() + make_interval(days => v_escrow_days)
            );

            INSERT INTO wallet.ledger (account_id, transaction_id, description, type, amount, balance_after)
            VALUES (NEW.beneficiary_id, NEW.transaction_id, 'Payment received (Escrow)', 'credit', NEW.net_amount, v_bal);
        END IF;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_payment_success
    AFTER INSERT OR UPDATE ON payments.transactions
    FOR EACH ROW
    EXECUTE FUNCTION wallet.process_payment_success();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION wallet.resolve_booking_success(
    p_source_id UUID
) RETURNS VOID AS $$
---
-- Name: wallet.resolve_booking_success(UUID)
-- Type: Utility Function
-- Description: Finalizes a successful session/booking. Moves gross funds out of the
--              payer's locked balance, pushes net funds into the beneficiary's pending
--              balance, and registers escrow release timers.
---
DECLARE
    v_total_gross       NUMERIC := 0;
    v_total_net         NUMERIC := 0;
    v_payer_id          UUID;
    v_beneficiary_id    UUID;
    v_escrow_days       INTEGER;
    v_payer_bal         NUMERIC;
    v_beneficiary_bal   NUMERIC;
    tx                  RECORD;
    v_short_ref         TEXT;
BEGIN
    SELECT
        SUM(amount),
        SUM(net_amount),
        MAX(payer_id::text)::uuid,
        MAX(beneficiary_id::text)::uuid
    INTO v_total_gross, v_total_net, v_payer_id, v_beneficiary_id
    FROM payments.transactions
    WHERE source_type = 'booking'
      AND source_id = p_source_id
      AND status = 'paid';

    IF v_total_gross IS NULL OR v_total_gross = 0 THEN
        RETURN;
    END IF;

    v_short_ref := '#' || upper(substring(p_source_id::text from 1 for 8));

    UPDATE wallet.accounts
    SET locked_balance = locked_balance - v_total_gross,
        version = version + 1,
        updated_at = now()
    WHERE user_id = v_payer_id
      AND locked_balance >= v_total_gross
    RETURNING available_balance INTO v_payer_bal;

    IF NOT FOUND THEN
        RAISE EXCEPTION 'Insufficient locked funds in payer account';
    END IF;

    INSERT INTO wallet.ledger (account_id, description, type, amount, balance_after)
    VALUES (v_payer_id, 'Session completed - funds released (Ref: ' || v_short_ref || ')', 'debit', v_total_gross, v_payer_bal);

    SELECT escrow_days INTO v_escrow_days FROM system.system_settings WHERE sys_id = TRUE;
    IF v_escrow_days IS NULL THEN
        RAISE EXCEPTION 'SYSTEM_SETTINGS_ERROR: escrow_days is missing';
    END IF;

    INSERT INTO wallet.accounts (user_id, available_balance, pending_balance, locked_balance)
    VALUES (v_beneficiary_id, 0, v_total_net, 0)
    ON CONFLICT (user_id) DO UPDATE
    SET pending_balance = wallet.accounts.pending_balance + EXCLUDED.pending_balance,
        version = wallet.accounts.version + 1,
        updated_at = now()
    RETURNING available_balance INTO v_beneficiary_bal;

    INSERT INTO wallet.ledger (account_id, description, type, amount, balance_after)
    VALUES (v_beneficiary_id, 'Session completed - funds in escrow (Ref: ' || v_short_ref || ')', 'credit', v_total_net, v_beneficiary_bal);

    FOR tx IN
        SELECT * FROM payments.transactions
        WHERE source_type = 'booking' AND source_id = p_source_id AND status = 'paid'
    LOOP
        INSERT INTO wallet.escrow_holds (user_id, transaction_id, source_type, source_id, amount, release_at)
        VALUES (
            v_beneficiary_id, tx.transaction_id, tx.source_type, tx.source_id,
            tx.net_amount, now() + make_interval(days => v_escrow_days)
        );
    END LOOP;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION wallet.resolve_booking_cancellation(
    p_source_id UUID
) RETURNS VOID AS $$
---
-- Name: wallet.resolve_booking_cancellation(UUID)
-- Type: Utility Function
-- Description: Reverses a session booking prior to fulfillment. Unlocks the payer's
--              funds and moves them back from locked balance to available balance.
---
DECLARE
    v_total_amount  NUMERIC := 0;
    v_payer_id      UUID;
    v_payer_avail   NUMERIC;
    v_short_ref     TEXT;
BEGIN
    SELECT SUM(amount), MAX(payer_id::text)::uuid
    INTO v_total_amount, v_payer_id
    FROM payments.transactions
    WHERE source_type = 'booking'
      AND source_id = p_source_id
      AND status = 'paid';

    IF v_total_amount IS NULL OR v_total_amount = 0 THEN
        RETURN;
    END IF;

    v_short_ref := '#' || upper(substring(p_source_id::text from 1 for 8));

    UPDATE wallet.accounts
    SET locked_balance = locked_balance - v_total_amount,
        available_balance = available_balance + v_total_amount,
        version = version + 1,
        updated_at = now()
    WHERE user_id = v_payer_id
      AND locked_balance >= v_total_amount
    RETURNING available_balance INTO v_payer_avail;

    IF NOT FOUND THEN
        RAISE EXCEPTION 'Insufficient locked funds in payer account';
    END IF;

    INSERT INTO wallet.ledger (account_id, description, type, amount, balance_after)
    VALUES (v_payer_id, 'Session cancelled - funds refunded (Ref: ' || v_short_ref || ')', 'credit', v_total_amount, v_payer_avail);
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION wallet.resolve_recurring_cycle_success(
    p_enrollment_id UUID
) RETURNS VOID AS $$
---
-- Name: wallet.resolve_recurring_cycle_success(UUID)
-- Type: Utility Function
-- Description: Locates the active paid invoice for a recurring plan or group cycle
--              and dispatches internal settlement execution.
---
DECLARE
    v_invoice_id UUID;
BEGIN
    SELECT invoice_id INTO v_invoice_id
    FROM payments.invoices
    WHERE source_id = p_enrollment_id
      AND source_type IN ('recurring_plan', 'async_tier', 'group_session')
      AND status = 'paid'
    ORDER BY created_at DESC
    LIMIT 1;

    IF v_invoice_id IS NULL THEN
        RAISE EXCEPTION 'NO_PAID_INVOICE_FOUND';
    END IF;

    PERFORM wallet.internal_settle_funds(v_invoice_id);
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION wallet.internal_settle_funds(
    p_invoice_id UUID
) RETURNS VOID AS $$
---
-- Name: wallet.internal_settle_funds(UUID)
-- Type: Internal Utility Function
-- Description: Settles a specific invoice by clearing payer locked balances and
--              depositing net proceeds into the beneficiary's pending escrow bucket.
---
DECLARE
    v_is_settled        BOOLEAN;
    v_rec               RECORD;
    v_new_payer_bal     NUMERIC;
    v_new_benef_bal     NUMERIC;
    v_beneficiary_id    UUID;
    v_escrow_days       INTEGER;
BEGIN
    SELECT is_settled INTO v_is_settled
    FROM payments.invoices
    WHERE invoice_id = p_invoice_id FOR UPDATE;

    IF v_is_settled THEN
        RETURN;
    END IF;

    SELECT
        i.user_id AS payer_id,
        i.invoice_number,
        i.source_id AS enrollment_id,
        SUM(t.amount) AS total_gross,
        SUM(t.net_amount) AS total_net,
        array_agg(DISTINCT t.beneficiary_id) AS beneficiary_ids
    INTO v_rec
    FROM payments.invoices i
    JOIN payments.transactions t ON i.invoice_id = t.invoice_id
    WHERE i.invoice_id = p_invoice_id AND t.status = 'paid'
    GROUP BY i.invoice_id, i.user_id, i.invoice_number, i.source_id;

    IF v_rec.beneficiary_ids IS NULL OR array_length(v_rec.beneficiary_ids, 1) = 0 THEN
        RAISE EXCEPTION 'DATA_INTEGRITY_ERROR: No beneficiaries found for invoice %', p_invoice_id;
    END IF;

    IF array_length(v_rec.beneficiary_ids, 1) > 1 THEN
        RAISE EXCEPTION 'DATA_INTEGRITY_ERROR: Multiple distinct beneficiaries found for invoice %', p_invoice_id;
    END IF;

    v_beneficiary_id := v_rec.beneficiary_ids[1];

    UPDATE wallet.accounts
    SET locked_balance = locked_balance - v_rec.total_gross,
        version = version + 1,
        updated_at = now()
    WHERE user_id = v_rec.payer_id
    RETURNING available_balance INTO v_new_payer_bal;

    INSERT INTO wallet.ledger (account_id, description, type, amount, balance_after)
    VALUES (v_rec.payer_id, 'Care cycle funds released (Inv: ' || v_rec.invoice_number || ')', 'debit', v_rec.total_gross, v_new_payer_bal);

    SELECT escrow_days INTO v_escrow_days FROM system.system_settings WHERE sys_id = TRUE;
    IF v_escrow_days IS NULL THEN
        RAISE EXCEPTION 'SYSTEM_SETTINGS_ERROR: escrow_days is missing';
    END IF;

    INSERT INTO wallet.accounts (user_id, available_balance, pending_balance, locked_balance)
    VALUES (v_beneficiary_id, 0, v_rec.total_net, 0)
    ON CONFLICT (user_id) DO UPDATE
    SET pending_balance = wallet.accounts.pending_balance + EXCLUDED.pending_balance,
        version = wallet.accounts.version + 1,
        updated_at = now()
    RETURNING available_balance INTO v_new_benef_bal;

    INSERT INTO wallet.ledger (account_id, description, type, amount, balance_after)
    VALUES (v_beneficiary_id, 'Care cycle funds in escrow (Inv: ' || v_rec.invoice_number || ')', 'credit', v_rec.total_net, v_new_benef_bal);

    INSERT INTO wallet.escrow_holds (user_id, transaction_id, source_type, source_id, amount, release_at)
    SELECT v_beneficiary_id, transaction_id, source_type, source_id, net_amount, now() + make_interval(days => v_escrow_days)
    FROM payments.transactions WHERE invoice_id = p_invoice_id AND status = 'paid';

    UPDATE payments.invoices SET is_settled = TRUE WHERE invoice_id = p_invoice_id;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION wallet.process_auto_payment(
    p_payer_id       UUID,
    p_beneficiary_id UUID,
    p_enrollment_id  UUID,
    p_amount         NUMERIC,
    p_description    TEXT,
    p_source_type    payments.source_type DEFAULT 'recurring_plan'
) RETURNS UUID AS $$
---
-- Name: wallet.process_auto_payment(UUID, UUID, UUID, NUMERIC, TEXT)
-- Type: Domain Business Function
-- Description: Executes an internal automated billing routine against a payer's available
--              balance to renew a recurring care plan or group session seat.
---
DECLARE
    v_invoice_id        UUID;
    v_invoice_num       VARCHAR;
    v_tx_id             UUID;
    v_platform_cut      NUMERIC;
    v_platform_fee      NUMERIC;
    v_billing_interval  INTERVAL;
BEGIN
    UPDATE wallet.accounts
    SET available_balance = available_balance - p_amount,
        version = version + 1,
        updated_at = now()
    WHERE user_id = p_payer_id
      AND available_balance >= p_amount;

    IF NOT FOUND THEN
        RAISE EXCEPTION 'Insufficient available funds for auto-pay';
    END IF;

    v_invoice_num := 'INV-' || to_char(now(), 'YYYYMMDD') || '-' || upper(substring(md5(random()::text) from 1 for 4));

    INSERT INTO payments.invoices (
        invoice_number, user_id, source_id, source_type,
        total_amount, paid_amount, status, due_date, description
    ) VALUES (
        v_invoice_num, p_payer_id, p_enrollment_id, p_source_type,
        p_amount, 0, 'unpaid', now(), p_description
    ) RETURNING invoice_id INTO v_invoice_id;

    SELECT platform_fee, billing_cycle_interval INTO v_platform_cut, v_billing_interval
    FROM system.system_settings WHERE sys_id = TRUE;

    IF v_platform_cut IS NULL OR v_billing_interval IS NULL THEN
        RAISE EXCEPTION 'SYSTEM_SETTINGS_ERROR: platform_fee or billing_cycle_interval missing';
    END IF;

    v_platform_fee := p_amount * v_platform_cut;

    INSERT INTO payments.transactions (
        invoice_id, payer_id, beneficiary_id, source_id, source_type,
        provider, amount, platform_fee, status, provider_ref
    ) VALUES (
        v_invoice_id, p_payer_id, p_beneficiary_id, p_enrollment_id, p_source_type,
        'wallet', p_amount, v_platform_fee, 'paid', 'internal_wallet_autopay'
    ) RETURNING transaction_id INTO v_tx_id;

    RETURN v_invoice_id;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION wallet.release_due_escrows()
RETURNS INTEGER AS $$
---
-- Name: wallet.release_due_escrows()
-- Type: Cron Job Execution Function
-- Description: Scans for matured escrow holds past their expiration window and sweeps them
--              from the beneficiary's pending balance into their available balance pool.
---
DECLARE
    hold                  RECORD;
    processed_count       INTEGER := 0;
    current_bal           NUMERIC;
    v_source_type         TEXT;
    v_invoice_number      TEXT;
    v_invoice_desc        TEXT;
    v_dynamic_description TEXT;
BEGIN
    FOR hold IN
        SELECT hold_id, user_id, transaction_id, amount
        FROM wallet.escrow_holds
        WHERE status = 'pending'
          AND release_at <= now()
        FOR UPDATE SKIP LOCKED
    LOOP
        SELECT t.source_type::text, i.invoice_number, i.description
        INTO v_source_type, v_invoice_number, v_invoice_desc
        FROM payments.transactions t
        JOIN payments.invoices i ON t.invoice_id = i.invoice_id
        WHERE t.transaction_id = hold.transaction_id;

        IF FOUND THEN
            v_dynamic_description := 'Escrow released: ' || v_invoice_desc || ' (Inv: ' || v_invoice_number || ')';
        ELSE
            v_dynamic_description := 'Escrow funds cleared to available balance';
        END IF;

        UPDATE wallet.accounts
        SET available_balance = available_balance + hold.amount,
            pending_balance = GREATEST(0, pending_balance - hold.amount),
            version = version + 1,
            updated_at = now()
        WHERE user_id = hold.user_id
        RETURNING available_balance INTO current_bal;

        UPDATE wallet.escrow_holds
        SET status = 'released',
            updated_at = now()
        WHERE hold_id = hold.hold_id;

        INSERT INTO wallet.ledger (
            account_id, transaction_id, description, type, amount, balance_after
        ) VALUES (
            hold.user_id, hold.transaction_id, v_dynamic_description,
            'credit'::payments.transaction_type, hold.amount, current_bal
        );

        processed_count := processed_count + 1;
    END LOOP;

    RETURN processed_count;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION wallet.request_withdrawal()
RETURNS trigger AS $$
---
-- Name: wallet.request_withdrawal()
-- Type: Trigger Function
-- Description: Validates withdrawal safety checks (account non-frozen, sufficient funds)
--              and handles debiting requested amounts from available funds.
---
DECLARE
    current_bal     NUMERIC;
    account_frozen  BOOLEAN;
    new_bal         NUMERIC;
    provider_label  TEXT;
BEGIN
    SELECT available_balance, is_frozen
    INTO current_bal, account_frozen
    FROM wallet.accounts
    WHERE user_id = NEW.user_id
    FOR UPDATE;

    IF account_frozen THEN
        RAISE EXCEPTION 'ACCOUNT_FROZEN: Withdrawals are disabled because this account is frozen.';
    END IF;

    IF current_bal IS NULL OR current_bal < NEW.amount THEN
        RAISE EXCEPTION 'Insufficient funds in wallet for withdrawal.';
    END IF;

    new_bal := current_bal - NEW.amount;

    UPDATE wallet.accounts
    SET available_balance = new_bal,
        version = version + 1,
        updated_at = now()
    WHERE user_id = NEW.user_id;

    IF NEW.destination_provider = 'mobile_money' THEN
        provider_label := 'Mobile Money';
    ELSIF NEW.destination_provider = 'bank_transfer' THEN
        provider_label := 'Bank Transfer';
    ELSE
        provider_label := INITCAP(REPLACE(NEW.destination_provider::text, '_', ' '));
    END IF;

    INSERT INTO wallet.ledger (
        account_id, description, type, amount, balance_after
    ) VALUES (
        NEW.user_id,
        format('Withdrawal to %s (%s)', provider_label, NEW.masked_destination),
        'debit'::payments.transaction_type,
        NEW.amount,
        new_bal
    );

    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_withdrawal_request
    BEFORE INSERT ON wallet.withdrawals
    FOR EACH ROW
    EXECUTE FUNCTION wallet.request_withdrawal();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION wallet.process_internal_refund(
    p_transaction_id    UUID,
    p_tx_created_at     TIMESTAMPTZ,
    p_refund_amount     NUMERIC,
    p_reason            TEXT
) RETURNS VOID AS $$
---
-- Name: wallet.process_internal_refund(UUID, TIMESTAMPTZ, NUMERIC, TEXT)
-- Type: Domain Business Function
-- Description: Processes full or partial refunds for paid transactions. Triggers clawbacks
--              on beneficiary pending/available balances or generates unpaid debt recovery
--              invoices if funds have already been cleared and withdrawn.
---
DECLARE
    v_tx                    RECORD;
    v_escrow                RECORD;
    v_total_refunded        NUMERIC;
    v_benef_avail           NUMERIC;
    v_payer_bal             NUMERIC;
    v_shortfall             NUMERIC;
    v_invoice_num           VARCHAR;
    v_short_ref             TEXT;
    v_pending_deduction     NUMERIC := 0;
    v_available_deduction   NUMERIC := 0;
BEGIN
    SELECT * INTO v_tx
    FROM payments.transactions
    WHERE transaction_id = p_transaction_id
      AND created_at = p_tx_created_at
      AND status = 'paid' FOR UPDATE;

    IF NOT FOUND THEN
        RAISE EXCEPTION 'TX_NOT_FOUND_OR_UNPAID';
    END IF;

    SELECT COALESCE(SUM(amount), 0) INTO v_total_refunded
    FROM payments.refunds WHERE transaction_id = p_transaction_id;

    IF (v_total_refunded + p_refund_amount) > v_tx.amount THEN
        RAISE EXCEPTION 'REFUND_EXCEEDS_ORIGINAL_TOTAL';
    END IF;

    INSERT INTO payments.refunds (transaction_id, amount, reason)
    VALUES (p_transaction_id, p_refund_amount, p_reason);

    IF v_tx.beneficiary_id IS NULL THEN
        UPDATE wallet.accounts
        SET locked_balance = locked_balance - p_refund_amount,
            available_balance = available_balance + p_refund_amount,
            version = version + 1,
            updated_at = now()
        WHERE user_id = v_tx.payer_id AND locked_balance >= p_refund_amount
        RETURNING available_balance INTO v_payer_bal;

        IF NOT FOUND THEN
            RAISE EXCEPTION 'INSUFFICIENT_LOCKED_FUNDS';
        END IF;

        INSERT INTO wallet.ledger (account_id, transaction_id, description, type, amount, balance_after)
        VALUES (v_tx.payer_id, v_tx.transaction_id, 'Refund: ' || p_reason, 'credit', p_refund_amount, v_payer_bal);
        RETURN;
    END IF;

    SELECT * INTO v_escrow
    FROM wallet.escrow_holds
    WHERE transaction_id = p_transaction_id AND status = 'pending' FOR UPDATE;

    IF FOUND THEN
        IF p_refund_amount >= v_escrow.amount THEN
            UPDATE wallet.escrow_holds
            SET status = 'cancelled', updated_at = now()
            WHERE hold_id = v_escrow.hold_id;

            v_pending_deduction := v_escrow.amount;
        ELSE
            UPDATE wallet.escrow_holds
            SET amount = amount - p_refund_amount, updated_at = now()
            WHERE hold_id = v_escrow.hold_id;

            v_pending_deduction := p_refund_amount;
        END IF;

        v_available_deduction := p_refund_amount - v_pending_deduction;

        UPDATE wallet.accounts
        SET pending_balance = pending_balance - v_pending_deduction,
            version = version + 1,
            updated_at = now()
        WHERE user_id = v_tx.beneficiary_id
        RETURNING available_balance INTO v_benef_avail;

        INSERT INTO wallet.ledger (account_id, transaction_id, description, type, amount, balance_after)
        VALUES (v_tx.beneficiary_id, v_tx.transaction_id, 'Refund clawback (Escrow)', 'debit', v_pending_deduction, v_benef_avail);
    ELSE
        v_available_deduction := p_refund_amount;
    END IF;

    IF v_available_deduction > 0 THEN
        SELECT available_balance INTO v_benef_avail
        FROM wallet.accounts
        WHERE user_id = v_tx.beneficiary_id FOR UPDATE;

        IF v_benef_avail >= v_available_deduction THEN
            UPDATE wallet.accounts
            SET available_balance = available_balance - v_available_deduction,
                version = version + 1,
                updated_at = now()
            WHERE user_id = v_tx.beneficiary_id;

            INSERT INTO wallet.ledger (account_id, transaction_id, description, type, amount, balance_after)
            VALUES (v_tx.beneficiary_id, v_tx.transaction_id, 'Refund clawback', 'debit', v_available_deduction, v_benef_avail - v_available_deduction);
        ELSE
            v_shortfall := v_available_deduction - v_benef_avail;

            UPDATE wallet.accounts
            SET available_balance = 0,
                is_frozen = TRUE,
                version = version + 1,
                updated_at = now()
            WHERE user_id = v_tx.beneficiary_id;

            IF v_benef_avail > 0 THEN
                INSERT INTO wallet.ledger (account_id, transaction_id, description, type, amount, balance_after)
                VALUES (v_tx.beneficiary_id, v_tx.transaction_id, 'Partial clawback (Account frozen)', 'debit', v_benef_avail, 0);
            END IF;

            v_invoice_num := 'DEBT-' || to_char(now(), 'YYYYMMDD') || '-' || upper(substring(md5(random()::text) from 1 for 4));
            v_short_ref := upper(substring(v_tx.transaction_id::text from 1 for 8));

            INSERT INTO payments.invoices (
                user_id, source_type, source_id, invoice_number, description,
                total_amount, status, due_date
            ) VALUES (
                v_tx.beneficiary_id,
                'refund_debt',
                v_tx.transaction_id,
                v_invoice_num,
                'Debt recovery for refunded transaction (Ref: #' || v_short_ref || ')',
                v_shortfall, 'unpaid', now() + interval '7 days'
            );
        END IF;
    END IF;

    UPDATE wallet.accounts
    SET available_balance = available_balance + p_refund_amount,
        version = version + 1,
        updated_at = now()
    WHERE user_id = v_tx.payer_id
    RETURNING available_balance INTO v_payer_bal;

    INSERT INTO wallet.ledger (account_id, transaction_id, description, type, amount, balance_after)
    VALUES (v_tx.payer_id, v_tx.transaction_id, 'Refund credit: ' || p_reason, 'credit', p_refund_amount, v_payer_bal);
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose Down
DROP SCHEMA IF EXISTS wallet CASCADE;
DROP SCHEMA IF EXISTS payments CASCADE;
