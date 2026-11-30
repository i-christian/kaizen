-- name: AcquireInvoiceLock :one
select pg_try_advisory_xact_lock(hashtext(sqlc.arg('user_id') || sqlc.arg('source_type') || sqlc.arg('source_id')));

-- name: CreateNewInvoice :one
-- Creates a new invoice for a specific user and domain source.
insert into payments.invoices (
    invoice_id, user_id, source_type, source_id, invoice_number, 
    description, total_amount, currency, due_date, metadata, created_at
)
values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
    returning *;

-- name: GetInvoiceByUserAndSource :one
-- GetInvoiceByUserAndSource retrieves an ACTIVE (unpaid, partial, overdue) invoice for a specific user and domain source.
-- This guarantees we don't return paid invoices from previous billing cycles.
select
    invoice_id,
    user_id, 
    invoice_number,
    description,
    source_type,
    source_id,
    currency,
    total_amount,
    paid_amount,
    created_at,
    status,
    due_date,
    paid_at,
    metadata
from payments.invoices 
    where user_id = $1 
        and source_type = $2
        and source_id = $3
        and status IN ('unpaid', 'partial', 'overdue')
    order by created_at desc
limit 1;


-- name: CheckUnpaidInvoiceExists :one
select exists (
    select 1 
    from payments.invoices 
    where user_id = $1 
      and source_type = $2 
      and source_id = $3 
      and status in ('unpaid', 'partial', 'overdue')
);

-- name: GetInvoiceDetails :one
select 
    i.invoice_id, 
    i.invoice_number, 
    i.total_amount, 
    i.paid_amount,
    i.source_type,
    i.currency,
    i.source_id,
    i.status,
    i.user_id,
    i.metadata,
    i.created_at,
    u.first_name,
    u.last_name,
    u.email
from payments.invoices i
    join identity.users u
        on i.user_id = u.user_id
where i.invoice_id = $1
    and i.created_at = $2
    limit 1;

-- name: GetInvoiceStatus :one
select
    i.invoice_id,
    i.invoice_number, 
    i.total_amount,
    i.created_at, 
    i.paid_amount,
    i.source_type,
    i.source_id,
    i.status,
    i.user_id
from payments.invoices i
    where i.invoice_id = $1
    and i.created_at = $2;

-- name: VoidInvoiceBySource :exec
update payments.invoices
set status = 'void',
    updated_at = now()
where source_id = $1 
  and source_type = $2
  and status = 'unpaid';
    
-- name: RecordExternalPaymentCharge :one
insert into payments.track_payments(charge_id, payment_provider, invoice_id, invoice_created_at)
    values($1, $2, $3, $4)
returning *;

-- name: GetPaymentChargeTracking :one
select
    charge_id,
    payment_provider,
    invoice_created_at,
    invoice_id
from payments.track_payments
    where charge_id = $1;

-- name: ListStalePaymentTracks :many
select
    t.charge_id,
    t.payment_provider,
    t.invoice_id,
    t.invoice_created_at,
    t.created_at,
    t.expires_at
from payments.track_payments t
join payments.invoices i
    on t.invoice_id = i.invoice_id
    and t.invoice_created_at = i.created_at
where t.expires_at is null 
    and t.created_at < now() - interval '59 minutes'
    and i.status in ('unpaid', 'partial')
    and not exists (
        select 1 
        from payments.transactions tx 
            where tx.provider_ref = t.charge_id
    )
limit 50;

-- name: SoftDeletePaymentChargeTracking :exec
update payments.track_payments
    set expires_at = $1
where charge_id = $2;

-- name: TryAcquirePaymentLock :one
-- Purpose: Prevents race conditions between webhooks and polling workers
select pg_try_advisory_xact_lock(hashtext(sqlc.arg('provider_ref')));

-- name: RecordPayment :one
insert into payments.transactions (
    transaction_id,
    invoice_id, 
    payer_id,
    beneficiary_id,
    provider_ref, 
    amount, 
    platform_fee, 
    currency,
    original_amount,
    original_currency,
    exchange_rate,
    provider, 
    source_type,
    source_id,
    status,
    provider_metadata,
    created_at
) values (
    $1, $2, $3, $4, $5, $6,
    (select ($6::numeric * platform_fee) from system.system_settings limit 1),
    'MWK', $7, $8, $9, $10, $11, $12, 'paid', $13, $14
) returning *;

-- name: CheckPaymentExists :one
-- CheckPaymentExists requires  approximate creation time to avoid scanning wrong partitions. 
select
    exists(
        select 1
            from payments.transactions
                where provider_ref = $1
                    and created_at > now() - (sqlc.arg('created_before')::int * interval '1 day'));

-- name: UpdateTransactionStatusByRef :one
-- Note: The trigger 'trg_payment_success' handles the wallet credit!
update payments.transactions
    set
        status = $2,
        provider_metadata = $3,
        updated_at = now()
where provider_ref = $1
    and created_at = $4
    returning *;

-- name: RecordPaymentTracking :one
insert into payments.track_payments (charge_id, payment_provider, invoice_id, invoice_created_at)
    values ($1, $2, $3, $4)
returning *;

-- name: GetPaymentTracking :one
select
    charge_id,
    payment_provider,
    invoice_id,
    invoice_created_at,
    expires_at
from payments.track_payments
    where charge_id = $1;

-- name: ConfirmBooking :exec
update tutoring.bookings 
    set status = 'confirmed', updated_at = now() 
where booking_id = sqlc.arg('invoice_source_id')
    and status = 'awaiting_payment';

-- name: RecordProductPurchase :exec
insert into marketplace.purchases (product_id, buyer_id, status, price) 
values ($1, $2, $3, $4)
    on conflict (product_id, buyer_id) 
    do update set 
        status = excluded.status, 
        price = excluded.price,
        updated_at = now();

-- name: ConfirmAssignmentPayment :exec
update assignments.requests 
    set status = 'completed', updated_at = now() 
where request_id = sqlc.arg('invoice_source_id')
    and status = 'awaiting_payment';

-- name: ConfirmGroupClassEnrollment :exec
-- Confirms the enrollment dynamically based on the class type
-- Anchors  the payment to their previous billing cycle, to prevent late payments from pushing the cycle forward.
-- If they were suspended or their billing date is way in the past (> 1 month), start fresh from now
update tutoring.group_class_enrollments e
set
    status = 'active',
    auto_renew = case
        when c.class_type = 'workshop' then false else true end,
    next_billing_at = case 
        when c.class_type = 'workshop'
            then null
        when e.status = 'suspended' or e.next_billing_at < (now() - interval '1 month')
            then now() + interval '1 month'
        when e.next_billing_at <= now()
            then e.next_billing_at + interval '1 month'
        else coalesce(e.next_billing_at, now()) + interval '1 month'
    end,
    updated_at = now()
from tutoring.group_classes c
where e.class_id = c.class_id
  and e.enrollment_id = sqlc.arg('invoice_source_id');

-- name: CountUserInvoices :one
select count(*)
    from payments.invoices
where user_id = $1;

-- name: ListUserInvoices :many
select 
    invoice_id, 
    invoice_number, 
    source_type, 
    total_amount, 
    paid_amount, 
    status, 
    created_at
from payments.invoices
where user_id = $1
and (
    sqlc.narg('cursor_created_at')::timestamptz is null or
    sqlc.narg('cursor_id')::uuid is null or
    (created_at, invoice_id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid)
)
order by created_at desc, invoice_id desc
limit sqlc.arg('limit_param')::int;


-- name: GetTotalUnpaidInvoices :one
-- Calculates the sum of (total_amount - paid_amount) for all non-void/non-paid invoices
select 
    coalesce(sum(total_amount - paid_amount), 0)::numeric as total_outstanding
from payments.invoices
where user_id = $1 
    and status not in ('paid','void');


-- name: CountUserPendingInvoices :one
select count(*) 
from payments.invoices
where user_id = $1 
    and status in ('unpaid', 'partial', 'overdue');

-- name: ResolveBookingSuccess :exec
select wallet.resolve_booking_success($1);

-- name: ResolveBookingCancellation :exec
select wallet.resolve_booking_cancellation($1);

-- name: DebitWalletAccount :one
-- Safely deducts balance only if sufficient funds exist
update wallet.accounts
set available_balance = available_balance - $2,
    version = version + 1,
    updated_at = now()
where user_id = $1
    and available_balance >= $2
returning available_balance;

-- name: InsertLedgerEntry :exec
insert into wallet.ledger (account_id, transaction_id, description, type, amount, balance_after)
values ($1, $2, $3, $4, $5, $6);

