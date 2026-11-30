-- name: GetWalletBalance :one
-- System settings table only has one row always
select
    wa.user_id,
    wa.available_balance,
    wa.pending_balance,
    wa.locked_balance,
    wa.is_frozen,
    wa.currency,
    ss.escrow_days,
    ss.exchange_rate_usd_mwk
from wallet.accounts wa
    cross join system.system_settings ss
where wa.user_id = $1;

-- name: EnsureWalletExists :one
insert into wallet.accounts (user_id, currency)
    values ($1, $2)
on conflict (user_id)
    do update
        set updated_at = now()
returning *;

-- name: FreezeAccount :one
-- Freezes a user account
update wallet.accounts
    set is_frozen = true,
        updated_at = now(),
        version = version + 1
    where user_id =  $1
        returning *;

-- name: UnfreezeAccount :one
-- Unfreezes a user account to restore withdrawal capabilities
update wallet.accounts
    set is_frozen = false,
        updated_at = now(),
        version = version + 1
    where user_id = $1
        returning *;

-- name: CountLedgerEntries :one
select
    count(*)
from wallet.ledger
where account_id = $1
    and
        case
            when sqlc.narg('type')::payments.transaction_type is null then true
            else type = sqlc.narg('type')::payments.transaction_type
        end;


-- name: ListLedgerEntries :many
select
    l.entry_id, 
    l.description, 
    l.type, 
    l.amount, 
    l.balance_after, 
    l.created_at,
    t.source_id,
    t.source_type
from wallet.ledger l
left join payments.transactions t
    on l.transaction_id = t.transaction_id
where l.account_id = $1
and (
    sqlc.narg('type')::payments.transaction_type is null or
    l.type = sqlc.narg('type')::payments.transaction_type
)
and (
    sqlc.narg('cursor_created_at')::timestamptz is null or
    sqlc.narg('cursor_id')::uuid is null or
    (l.created_at, l.entry_id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid)
)
order by l.created_at desc, l.entry_id desc
limit sqlc.arg('limit_param')::int;


-- name: CreateWithdrawalRequest :one
-- Note: The trigger 'trg_withdrawal_request' handles the balance deduction!
insert into wallet.withdrawals (
    user_id, amount, destination_account, masked_destination, destination_provider, provider_ref
) values (
    $1, $2, $3, $4, $5, $6
) returning *;


-- name: CreateLedgerEntry :one
-- records a manual adjustment in the ledger and captures the current balance snapshot.
-- this is used for edge cases like manual refunds where the standard withdrawal trigger 
-- isn't invoked, ensuring the audit trail remains complete.
insert into wallet.ledger (
    entry_id, 
    account_id, 
    description, 
    type, 
    amount, 
    balance_after,
    created_at 
) values (
    $1, $2, $3, $4, $5, 
    (select available_balance from wallet.accounts where user_id = $2),
    $6
) returning *;

-- name: GetLedgerEntry :one
select
    entry_id,
    account_id,
    transaction_id,
    description, type,
    amount,
    balance_after,
    created_at
from wallet.ledger
    where entry_id = $1
        and created_at = $2
    limit 1;


-- name: GetWalletEarningTrend :one
with metrics as (
    select 
        coalesce(sum(amount) filter (
            where created_at >= now() - interval '30 days'
        ), 0)::numeric as current_total,
        coalesce(sum(amount) filter (
            where created_at >= now() - interval '60 days' 
              and created_at < now() - interval '30 days'
        ), 0)::numeric as previous_total
    from wallet.ledger
    where account_id = $1 
      and type = 'credit'::payments.transaction_type
      and created_at >= now() - interval '60 days'
)
select 
    current_total,
    previous_total,
    (case 
        when previous_total = 0 and current_total > 0 then 100.0
        when previous_total = 0 then 0.0
        else ((current_total - previous_total) / previous_total) * 100.0
    end)::double precision as percentage_change
from metrics;

-- name: ListStaleWithdrawals :many
select
    withdrawal_id,
    user_id,
    amount,
    destination_provider,
    provider_ref 
from wallet.withdrawals 
where status = 'pending'::wallet.withdrawal_status 
    and created_at < (now() - sqlc.arg('duration')::interval)
limit 50;

-- name: UpdateWithdrawalStatus :one
-- UpdateWithdrawalStatus updates withdraws status in the database to stop the cron job from retrying the checking.
-- We lock the row to 'pending' to prevent race conditions
update wallet.withdrawals
set status = $2,
    provider_metadata = coalesce($3, provider_metadata),
    failure_reason = coalesce($4, failure_reason), 
    updated_at = now()
where provider_ref = $1
    and status = 'pending'::wallet.withdrawal_status
returning *;

-- name: RefundWithdrawalBalance :one
-- RefundWithdrawalBalance is used when external API fails.
-- It atomically adds the funds back and bumps the version for concurrency control
update wallet.accounts
set available_balance = available_balance + $2,
    version = version + 1,
    updated_at = now()
where user_id = $1
    returning *;

-- name: ReleaseDueEscrows :one
select wallet.release_due_escrows();
