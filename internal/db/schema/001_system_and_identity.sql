-- +goose Up
CREATE EXTENSION IF NOT EXISTS "pg_trgm";
CREATE EXTENSION IF NOT EXISTS "citext";
CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE SCHEMA IF NOT EXISTS system;

CREATE TABLE IF NOT EXISTS system.system_settings (
    sys_id                      BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (sys_id),
    payments_enabled            BOOLEAN NOT NULL DEFAULT TRUE,
    recurring_billing_enabled   BOOLEAN NOT NULL DEFAULT TRUE,
    peer_chat_enabled           BOOLEAN NOT NULL DEFAULT TRUE,
    on_demand_enabled           BOOLEAN NOT NULL DEFAULT FALSE,
    platform_fee                NUMERIC(5, 4) NOT NULL DEFAULT 0.1000,
    escrow_days                 INTEGER NOT NULL DEFAULT 7,
    billing_cycle_interval      INTERVAL NOT NULL DEFAULT '1 month'::interval,
    dispute_window_interval     INTERVAL NOT NULL DEFAULT '2 months'::interval,
    min_session_price           NUMERIC(10, 2) NOT NULL DEFAULT 5000.00,
    max_video_room_capacity     INTEGER NOT NULL DEFAULT 50,
    max_group_capacity          INTEGER NOT NULL DEFAULT 50,
    max_therapist_modalities    INTEGER NOT NULL DEFAULT 10,
    currency                    CHAR(3) NOT NULL DEFAULT 'MWK',
    exchange_rate_usd_mwk       NUMERIC(10, 4) NOT NULL DEFAULT 1750.0000,
    social_login_enabled        BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT now(),
    version                     INTEGER NOT NULL DEFAULT 1
);

INSERT INTO system.system_settings (
    sys_id, payments_enabled, recurring_billing_enabled, peer_chat_enabled, on_demand_enabled,
    platform_fee, escrow_days, billing_cycle_interval, dispute_window_interval,
    min_session_price, max_video_room_capacity, max_group_capacity, max_therapist_modalities,
    currency, exchange_rate_usd_mwk, social_login_enabled
) VALUES (
    TRUE, TRUE, TRUE, TRUE, FALSE,
    0.1000, 7, '1 month'::interval, '2 months'::interval,
    5000.00, 50, 50, 10,
    'MWK', 1750.0000, TRUE
)
ON CONFLICT (sys_id) DO NOTHING;

CREATE SCHEMA IF NOT EXISTS identity;

CREATE TYPE identity.gender AS ENUM ('M', 'F');
CREATE TYPE identity.user_role AS ENUM ('patient', 'therapist', 'admin', 'support');
CREATE TYPE identity.token_purpose AS ENUM ('email_verification', 'password_reset', 'session_access', 'email_change');
CREATE TYPE identity.user_status AS ENUM ('online', 'offline', 'blocked');

CREATE TABLE identity.users (
    user_id             UUID PRIMARY KEY DEFAULT uuidv7(),
    email               CITEXT UNIQUE,
    phone               TEXT UNIQUE,
    password_hash       TEXT NOT NULL,
    has_local_password  BOOLEAN NOT NULL DEFAULT TRUE,

    first_name          VARCHAR(30) NOT NULL,
    last_name           VARCHAR(30) NOT NULL,
    gender              identity.gender NOT NULL,
    date_of_birth       DATE NOT NULL,
    username            VARCHAR(20) UNIQUE,

    role                identity.user_role NOT NULL,
    status              identity.user_status NOT NULL DEFAULT 'offline',
    email_verified      BOOLEAN NOT NULL DEFAULT FALSE,
    timezone            VARCHAR(50) NOT NULL DEFAULT 'Africa/Blantyre',

    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    is_deleted          BOOLEAN NOT NULL DEFAULT FALSE,
    username_updated_at TIMESTAMPTZ,
    version             INTEGER NOT NULL DEFAULT 1,
    last_seen           TIMESTAMPTZ,
    last_login          TIMESTAMPTZ,

    CHECK (
        (username NOT ILIKE 'admin%' OR role = 'admin') AND
        (username NOT ILIKE 'support%' OR role = 'support') AND
        (username NOT ILIKE 'system%') AND
        (username NOT IN ('therapist', 'patient', 'staff', 'moderator', 'supervisor'))
    ),

    CONSTRAINT users_contact_policy_chk CHECK (
        (role = 'patient' AND (email IS NOT NULL OR phone IS NOT NULL))
        OR
        (role IN ('therapist', 'admin', 'support') AND email IS NOT NULL)
    )
) WITH (fillfactor = 90);

CREATE INDEX idx_users_role ON identity.users(role);
CREATE INDEX idx_users_status ON identity.users(status);
CREATE INDEX idx_users_active ON identity.users(user_id) WHERE is_deleted = FALSE;
CREATE INDEX idx_users_fullname_trgm ON identity.users USING gin ((first_name || ' ' || last_name) gin_trgm_ops);
CREATE INDEX idx_users_username_trgm ON identity.users USING gin (username gin_trgm_ops);
CREATE INDEX idx_users_email_trgm ON identity.users USING gin (email gin_trgm_ops);
CREATE INDEX idx_users_active_search ON identity.users (last_name, first_name) WHERE is_deleted = FALSE;

CREATE TABLE identity.action_tokens (
    token_hash  BYTEA PRIMARY KEY,
    user_id     UUID NOT NULL REFERENCES identity.users(user_id) ON DELETE CASCADE,
    purpose     identity.token_purpose NOT NULL,
    payload     JSONB,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at  TIMESTAMPTZ NOT NULL,
    used        BOOLEAN NOT NULL DEFAULT FALSE
) WITH (fillfactor = 90);

CREATE INDEX idx_action_tokens_created_at_brin ON identity.action_tokens USING BRIN (created_at);
CREATE INDEX idx_action_tokens_user_id ON identity.action_tokens(user_id);
CREATE INDEX idx_action_tokens_expires_at ON identity.action_tokens (expires_at);

CREATE TABLE IF NOT EXISTS identity.sessions (
    token   TEXT PRIMARY KEY,
    data    BYTEA NOT NULL,
    expiry  TIMESTAMPTZ NOT NULL
) WITH (fillfactor = 85);

CREATE INDEX IF NOT EXISTS sessions_expiry_idx ON identity.sessions (expiry);

CREATE TABLE identity.user_sessions (
    user_id     UUID NOT NULL REFERENCES identity.users(user_id) ON DELETE CASCADE,
    token       TEXT NOT NULL REFERENCES identity.sessions(token) ON DELETE CASCADE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, token)
);

CREATE TABLE identity.staff_profiles (
    user_id                 UUID PRIMARY KEY REFERENCES identity.users(user_id) ON DELETE CASCADE,
    department              VARCHAR(255),
    can_verify_therapists   BOOLEAN NOT NULL DEFAULT FALSE,
    can_settle_disputes     BOOLEAN NOT NULL DEFAULT FALSE,
    can_refund_payments     BOOLEAN NOT NULL DEFAULT FALSE,
    can_moderate_rooms      BOOLEAN NOT NULL DEFAULT TRUE,
    created_at              TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION identity.fn_ensure_user_is_staff()
RETURNS TRIGGER AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM identity.users
        WHERE user_id = NEW.user_id
          AND role IN ('support', 'admin')
    ) THEN
        RAISE EXCEPTION 'User ID % must have "support" or "admin" role to have a staff profile.', NEW.user_id;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_validate_staff_role
    BEFORE INSERT OR UPDATE ON identity.staff_profiles
    FOR EACH ROW EXECUTE FUNCTION identity.fn_ensure_user_is_staff();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION identity.fn_generate_username()
RETURNS TRIGGER AS $$
BEGIN
    IF NEW.username IS NULL OR btrim(NEW.username) = '' THEN
        NEW.username := NEW.role::text || '_' || substr(md5(random()::text || clock_timestamp()::text), 1, 6);
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_generate_username
    BEFORE INSERT ON identity.users
    FOR EACH ROW EXECUTE FUNCTION identity.fn_generate_username();

ALTER TABLE identity.users ALTER COLUMN username SET NOT NULL;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION identity.protect_admin_user()
RETURNS TRIGGER AS $$
BEGIN
    IF (TG_OP = 'UPDATE') THEN
        IF OLD.role = 'admin' AND NEW.role <> 'admin' THEN
            RAISE EXCEPTION 'Security Violation: Admin role cannot be removed from a user.';
        END IF;
        IF OLD.role <> 'admin' AND NEW.role = 'admin' THEN
            RAISE EXCEPTION 'Security Violation: Cannot elevate a user to admin status via application update.';
        END IF;
        RETURN NEW;
    END IF;

    IF (TG_OP = 'DELETE') THEN
        IF OLD.role = 'admin' THEN
            RAISE EXCEPTION 'Security Violation: Admin users cannot be deleted.';
        END IF;
        RETURN OLD;
    END IF;

    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_protect_admin_user
    BEFORE UPDATE OR DELETE ON identity.users
    FOR EACH ROW EXECUTE FUNCTION identity.protect_admin_user();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION identity.fn_prevent_role_downgrade()
RETURNS TRIGGER AS $$
BEGIN
    IF OLD.role = 'therapist' AND NEW.role != 'therapist' THEN
        PERFORM 1 FROM information_schema.tables WHERE table_schema = 'care' AND table_name = 'therapist_profiles';
        IF FOUND THEN
            PERFORM 1 FROM care.therapist_profiles WHERE therapist_id = OLD.user_id;
            IF FOUND THEN
                RAISE EXCEPTION 'Cannot change role from therapist to % while an active therapist profile exists.', NEW.role;
            END IF;
        END IF;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_protect_therapist_role
    BEFORE UPDATE ON identity.users
    FOR EACH ROW EXECUTE FUNCTION identity.fn_prevent_role_downgrade();

-- +goose Down
DROP SCHEMA IF EXISTS identity CASCADE;
DROP SCHEMA IF EXISTS system CASCADE;
DROP EXTENSION IF EXISTS "citext";
DROP EXTENSION IF EXISTS "pg_trgm";
DROP EXTENSION IF EXISTS btree_gist;
