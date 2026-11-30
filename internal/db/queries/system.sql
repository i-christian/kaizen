-- name: UpdateSystemSettings :one
update system.system_settings
set 
    platform_fee = $1, 
    escrow_days = $2,
    billing_cycle_interval = sqlc.arg('billing_cycle_interval')::text::interval,
    dispute_window_interval = sqlc.arg('dispute_window_interval')::text::interval,
    min_group_class_price = sqlc.arg('min_group_class_price'),
    assignment_base_price = sqlc.arg('assignment_base_price'),
    max_video_conference_capacity = sqlc.arg('max_video_conference_capacity'),
    max_group_class_capacity = sqlc.arg('max_group_class_capacity'),
    max_tutor_subjects = sqlc.arg('max_tutor_subjects'),
    max_active_gigs = sqlc.arg('max_active_gigs'),
    currency = sqlc.arg('currency'),
    exchange_rate_usd_mwk = sqlc.arg('exchange_rate_usd_mwk'),
    social_login_enabled = sqlc.arg('social_login_enabled'),
    updated_at = now(), 
    version = version + 1
where sys_id = true and version = $3
    returning 
        platform_fee, 
        escrow_days, 
        billing_cycle_interval::text, 
        dispute_window_interval::text, 
        min_group_class_price, 
        assignment_base_price, 
        max_video_conference_capacity, 
        max_group_class_capacity, 
        max_tutor_subjects, 
        max_active_gigs,
        currency, 
        exchange_rate_usd_mwk, 
        social_login_enabled, 
        updated_at, 
        version;

-- name: GetSystemSettings :one
select
    platform_fee,
    escrow_days,
    billing_cycle_interval::text as billing_cycle,
    dispute_window_interval::text as dispute_window,
    min_group_class_price,
    assignment_base_price,
    max_video_conference_capacity,
    max_group_class_capacity,
    max_tutor_subjects,
    max_active_gigs,
    currency,
    exchange_rate_usd_mwk,
    social_login_enabled,
    version,
    updated_at 
from system.system_settings 
    where sys_id = true 
limit 1;
