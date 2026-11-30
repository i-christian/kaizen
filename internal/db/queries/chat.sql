-- name: GetOrCreateDirectRoom :one
-- finds an existing private chat room between two users or creates one.
with target_users as (
    select sqlc.arg('user_a')::uuid as uid union all select sqlc.arg('user_b')::uuid as uid
),
existing_room as (
    select rm.room_id from messaging.room_members rm
    join messaging.rooms r on rm.room_id = r.room_id
    where r.type = 'direct'
    and rm.user_id in (select uid from target_users)
    group by rm.room_id
    having count(rm.user_id) = 2
),
new_room as (
    insert into messaging.rooms (type)
    select 'direct' where not exists (select 1 from existing_room)
    returning room_id
),
inserted_members as (
    insert into messaging.room_members (room_id, user_id)
    select nr.room_id, tu.uid from new_room nr cross join target_users tu
    returning room_id
)
select room_id from existing_room union all select room_id from inserted_members limit 1;

-- name: GetOrCreateBookingRoom :one
-- Uses the booking_id as the room_id for direct 1-to-1 mapping.
with room_entry as (
    insert into messaging.rooms (room_id, type, expires_at)
    values (sqlc.arg('booking_id'), 'booking', sqlc.arg('expires_at'))
    on conflict (room_id) do update set expires_at = excluded.expires_at
    returning room_id
),
members_entry as (
    insert into messaging.room_members (room_id, user_id)
    select re.room_id, u.uid from room_entry re
    cross join (select sqlc.arg('student_id')::uuid as uid union all select sqlc.arg('tutor_id')::uuid) u
    on conflict do nothing
    returning room_id
)
select room_id from room_entry;

-- name: GetOrCreateGroupClassRoom :one
-- Uses the session_id as the room_id. Registers the room and adds the authorized user.
with room_entry as (
    insert into messaging.rooms (room_id, type, expires_at)
    values (sqlc.arg('session_id'), 'generic', sqlc.arg('expires_at'))
    on conflict (room_id) do update set expires_at = excluded.expires_at
    returning room_id
),
members_entry as (
    insert into messaging.room_members (room_id, user_id)
    select room_id, sqlc.arg('user_id')::uuid from room_entry
    on conflict do nothing
    returning room_id
)
select room_id from room_entry;

-- name: CountUserRooms :one
-- Retrieves the total number of chat rooms for a user (for pagination)
select
    count(*)
from messaging.room_members rm
    where rm.user_id = sqlc.arg('user_id');

-- name: GetUserRooms :many
-- Retrieves a cursor-paginated list of chat rooms including pinned status.
with room_data as (
    select 
        r.room_id,
        r.created_at as room_created_at,
        rm.pinned_at,
        other_u.user_id as contact_id,
        other_u.username as contact_name,
        coalesce(m.content, '') as last_message_content,
        coalesce(m.created_at, r.created_at) as last_message_at,
        (
            select count(*) 
            from messaging.messages 
            where room_id = r.room_id 
                and messaging.messages.sender_id != sqlc.arg('user_id') 
                and is_read = false
        )::int as unread_count
    from messaging.room_members rm
    join messaging.rooms r
        on rm.room_id = r.room_id
    join messaging.room_members other_rm
        on other_rm.room_id = r.room_id
        and other_rm.user_id != sqlc.arg('user_id')
    join identity.users other_u
        on other_rm.user_id = other_u.user_id
        and other_u.is_deleted = false
    left join lateral (
        select content, created_at
        from messaging.messages
        where room_id = r.room_id
        order by created_at desc
        limit 1
    ) m on true
    where rm.user_id = sqlc.arg('user_id')
)
select * from room_data
where (
    sqlc.narg('cursor_time')::timestamptz is null or
    (last_message_at < sqlc.narg('cursor_time')::timestamptz) or
    (last_message_at = sqlc.narg('cursor_time')::timestamptz and room_id < sqlc.narg('cursor_id')::uuid)
)
order by pinned_at desc nulls last, last_message_at desc, room_id desc
limit sqlc.arg('limit_val');

-- name: InsertMessage :one
-- stores a new chat message sent by a user within a room.
insert into messaging.messages (room_id, sender_id, content)
values (
    sqlc.arg('room_id'), 
    sqlc.arg('sender_id'), 
    sqlc.arg('content')
)
returning *;

-- name: ClearChatHistory :exec
update messaging.room_members
    set cleared_at = now()
where room_id = sqlc.arg('room_id') 
    and user_id = sqlc.arg('user_id');

-- name: ToggleRoomPin :exec
-- Toggles the pinned status of a room for a specific user.
update messaging.room_members
set pinned_at = case when pinned_at is null then now() else null end
where room_id = sqlc.arg('room_id') and user_id = sqlc.arg('user_id');

-- name: CheckRoomPinStatus :one
-- Checks if the current user has pinned a specific room.
select (pinned_at is not null)::bool as is_pinned
from messaging.room_members
where room_id = sqlc.arg('room_id') 
    and user_id = sqlc.arg('user_id');

-- name: CheckRoomMembership :one
-- Verifies if a user is a participant in a specific room.
select exists(
    select 1 from messaging.room_members 
    where room_id = sqlc.arg('room_id')
        and user_id = sqlc.arg('user_id')
);

-- name: GetRoom :one
select room_id, created_at, type, expires_at 
from messaging.rooms 
where room_id = $1 limit 1;

-- name: GetRoomMessages :many
-- Retrieves a chronologically ordered and paginated list of messages for a room.
-- Retrieves messages ONLY if the user is a member of the room.
select
    m.message_id,
    m.sender_id,
    m.content,
    m.is_read,
    m.read_at,
    m.created_at
from messaging.messages m
where m.room_id = sqlc.arg('room_id')
    and exists(
        select 1 from messaging.room_members rm 
        where rm.room_id = sqlc.arg('room_id')
            and rm.user_id = sqlc.arg('user_id')
            and (rm.cleared_at is null or m.created_at > rm.cleared_at)
    )
    order by m.created_at asc
limit sqlc.arg('limit_val')
    offset sqlc.arg('offset_val');

-- name: GetRoomPartnerInfo :one
-- Fetches the username & userID of the other participant in a direct room.
select
    u.username,
    u.user_id,
    u.last_seen 
from messaging.room_members rm
    join identity.users u
        on rm.user_id = u.user_id
where rm.room_id = sqlc.arg('room_id') 
    and rm.user_id != sqlc.arg('user_id')
limit 1;

-- name: MarkRoomMessagesAsRead :exec
-- Marks all unread messages in a room not sent by the current user as read.
update messaging.messages
    set is_read = true,
    read_at = now()
where messaging.messages.room_id = sqlc.arg('room_id') 
    and sender_id != sqlc.arg('user_id') 
    and is_read = false
    and exists(
        select 1 from messaging.room_members 
        where room_id = sqlc.arg('room_id')
            and user_id = sqlc.arg('user_id')
    );

-- name: CountUnreadMessages :one
-- Counts unread messages in a room that were not sent by the current user.
select count(*)::int
from messaging.messages
where room_id = sqlc.arg('room_id')
    and sender_id != sqlc.arg('user_id')
    and is_read = false;

-- name: GetTotalUnreadChatMessages :one
-- counts all unread messages for a user across all rooms they are a member of.
select count(*)
from messaging.messages m
    join messaging.room_members rm
        on m.room_id = rm.room_id
where rm.user_id = sqlc.arg('user_id')
    and m.sender_id != sqlc.arg('user_id')
    and m.is_read = false;

-- name: GetRoomRecipient :one
-- finds the recipient ID in a direct (1-on-1) room.
select user_id
from messaging.room_members
where room_id = sqlc.arg('room_id')
    and user_id != sqlc.arg('user_id')
limit 1;

-- name: SoftDeleteRoom :exec
-- SoftDeleteRoom updates a room expiry day
update messaging.rooms
    set expires_at = $2
where room_id = $1;

-- name: DeleteRoom :exec
-- DeleteRoom removes room and cascades to room_members and messages automatically
delete from messaging.rooms 
    where room_id = $1;
