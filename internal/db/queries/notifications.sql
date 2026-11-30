-- name: CreateNewNotification :exec
-- creates a new system notification for a batch of users.
insert into messaging.notifications (id, user_id, type, message, link, created_at)
select
    unnest(sqlc.arg('notification_ids')::uuid[]),
    unnest(sqlc.arg('user_ids')::uuid[]),
    sqlc.arg('type')::messaging.notification_type,
    sqlc.arg('message'),
    sqlc.narg('link'),
    unnest(sqlc.arg('created_ats')::timestamptz[]);

-- name: ListUserNotifications :many
-- returns a keyset-paginated and filtered list of a user's notifications.
select
    id,
    type,
    user_id,
    message,
    is_read,
    link,
    created_at
from messaging.notifications
where user_id = $1
and (
    case
        when sqlc.narg('is_read_param')::boolean is null then true
        else is_read = sqlc.narg('is_read_param')
    end
)
and (
    sqlc.narg('cursor_created_at')::timestamptz is null or
    sqlc.narg('cursor_id')::uuid is null or
    (created_at, id) < (sqlc.narg('cursor_created_at')::timestamptz, sqlc.narg('cursor_id')::uuid)
)
order by created_at desc, id desc
limit sqlc.arg('limit_param')::int;

-- name: CountUserNotifications :one
-- returns the total count of notifications bounded by a 180-day window to prevent heavy cross-partition scans.
select count(*)
from messaging.notifications
where user_id = $1
and created_at > now() - interval '180 days'
and (sqlc.narg('is_read_param')::boolean is null or is_read = sqlc.narg('is_read_param'));

-- name: GetNotificationByID :one
-- retrieves a specific notification using its exact id and created_at partition key.
select
    id,
    type,
    message,
    is_read,
    link,
    created_at
from messaging.notifications
where id = $1
and user_id = $2
and created_at = $3;

-- name: GetUnreadNotificationCount :one
-- counts unread notifications from the last 30 days for the UI badge.
select count(*)
from messaging.notifications
where user_id = $1 
and is_read = false
and created_at > now() - interval '30 days';

-- name: MarkNotificationAsRead :exec
-- marks a single notification as read using exact partition routing.
update messaging.notifications
    set is_read = true
where id = $1 
and user_id = $2
and created_at = $3;

-- name: DeleteNotification :exec
-- deletes a single notification using exact partition routing.
delete from messaging.notifications
where id = $1 
and user_id = $2
and created_at = $3;

-- name: MarkSelectedNotificationsAsRead :exec
-- bulk updates notifications. requires a min_created_at boundary from the oldest selected item to prune partitions.
update messaging.notifications
    set is_read = true
where user_id = $1
and id = any(sqlc.arg('ids')::uuid[])
and created_at >= sqlc.arg('min_created_at')::timestamptz;

-- name: MarkSelectedNotificationsAsUnread :exec
-- bulk updates notifications to unread within a time boundary.
update messaging.notifications
    set is_read = false
where user_id = $1
and id = any(sqlc.arg('ids')::uuid[])
and created_at >= sqlc.arg('min_created_at')::timestamptz;

-- name: DeleteSelectedNotifications :exec
-- bulk deletes notifications within a time boundary.
delete from messaging.notifications
where user_id = $1
and id = any(sqlc.arg('ids')::uuid[])
and created_at >= sqlc.arg('min_created_at')::timestamptz;
