-- name: CreateAuditLog :one
-- inserts a new audit log record.
insert into messaging.audit_logs (
    actor_id,
    action_type,
    target_id,
    details,
    ip_address
) values (
    $1, 
    $2, 
    $3, 
    $4, 
    $5
)
returning *;

-- name: CountAuditLogs :one
-- counts recent audit logs bounded by a 90-day window for performance.
select count(*) 
from messaging.audit_logs
where created_at > now() - interval '90 days';

-- name: GetFullSystemLogs :many
-- joins with identity.users and uses keyset pagination for high-performance scrolling.
select
    al.log_id,
    al.action_type,
    al.created_at,
    coalesce(al.ip_address, '') as ip_address,
    coalesce(u.email, 'System') as actor_email,
    al.details
from messaging.audit_logs al
left join identity.users u on al.actor_id = u.user_id
where (
    sqlc.narg('cursor_created_at')::timestamptz is null or
    sqlc.narg('cursor_log_id')::uuid is null or
    (al.created_at, al.log_id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_log_id')::uuid)
)
order by al.created_at desc, al.log_id desc
limit sqlc.arg('limit_param')::int;
