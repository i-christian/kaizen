-- name: CreateUser :one
-- CreateUser adds a new user into the database returning user information.
insert into identity.users (
    first_name, 
    last_name, 
    username, 
    email, 
    gender, 
    date_of_birth, 
    role, 
    password_hash, 
    has_local_password, 
    email_verified, 
    timezone
)
values (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 
    coalesce(sqlc.narg('timezone')::text, 'Africa/Blantyre')
)
on conflict(email) 
    do nothing
returning *;

-- name: GetUserByIdentifier :one
-- Generic lookup for Login: checks email, phone, OR username
select 
    user_id, 
    first_name, 
    last_name, 
    password_hash, 
    role,
    phone, 
    email, 
    status,
    is_deleted,
    timezone, 
    email_verified 
from identity.users 
where 
    email = sqlc.arg(identifier);

-- name: GetUserPasswordHash :one
select
    user_id,
    role,
    password_hash
from identity.users
    where user_id = $1;

-- name: GetUserStatusCheck :one
select
    status,
    is_deleted 
from identity.users 
    where user_id = $1;

-- name: GetUserForNotification :one
-- fetches essential contact details for sending automated system notifications
select 
    email, 
    first_name, 
    last_name 
from identity.users 
    where user_id = $1;

-- name: GetUserName :one
-- retrieves user name given user id
select
    user_id,
    first_name,
    last_name,
    username
from identity.users
    where user_id = $1;

-- name: CheckUsernameExists :one
select exists(
    select 1 
    from identity.users 
    where username = $1
);

-- name: GetUserDetails :one
select
    u.user_id,
    u.last_name,
    u.username,
    u.first_name,
    u.gender,
    coalesce(u.email, '') as email,
    coalesce(u.phone, '') as phone,
    coalesce(u.timezone, 'UTC') as timezone,
    u.role,
    u.email_verified,
    u.has_local_password,
    u.username_updated_at,
    u.version
from
    identity.users u
where user_id = $1;

-- name: GetAllUserIDs :many
select user_id from identity.users;

-- name: CountUsers :one
select
    count(*)
from identity.users u
where
    u.is_deleted = false
    and (sqlc.arg('search_term')::text = '' or (u.first_name || ' ' || u.last_name) ilike '%' || sqlc.arg('search_term')::text || '%')
    and
    case
        when sqlc.narg('role')::identity.user_role is null then true
        else u.role = sqlc.narg('role')::identity.user_role
    end;


-- name: ListUsers :many
select
    u.user_id,
    u.last_name,
    u.first_name,
    u.gender,
    u.status,
    coalesce(u.email, '') as email,
    coalesce(u.phone, '') as phone,
    coalesce(u.timezone, 'UTC') as timezone,
    u.role,
    u.email_verified,
    u.version,
    tp.status as tutor_status
from identity.users u
left join tutoring.tutor_profiles tp
    on u.user_id = tp.tutor_id
    and u.role = 'tutor'
where
    u.is_deleted = false
    and (sqlc.arg('search_term')::text = '' or (u.first_name || ' ' || u.last_name) ilike '%' || sqlc.arg('search_term')::text || '%')
    and
    case
        when sqlc.narg('role')::identity.user_role is null then true
        else u.role = sqlc.narg('role')::identity.user_role
    end
    and
    (
        sqlc.narg('cursor_last_name')::text is null or
        (u.last_name, u.first_name, u.user_id) > (sqlc.narg('cursor_last_name')::text, sqlc.narg('cursor_first_name')::text, sqlc.narg('cursor_id')::uuid)
    )
order by
    u.last_name asc, u.first_name asc, u.user_id asc
limit sqlc.arg('limit_param')::int;

-- name: UserProfileUpdate :exec
update identity.users
    set first_name = coalesce($2, first_name),
    last_name = coalesce($3, last_name),
    gender = coalesce($4, gender),
    phone = coalesce($5, phone),
    updated_at = now(),
    version = version + 1
where user_id = $1
    and version = $6;

-- name: UpdateUserRole :exec
update identity.users
    set role = coalesce($2, role),
    updated_at = now(),
    version = version + 1
where user_id = $1;

-- name: UpdateUserEmail :exec
update identity.users 
    set
        email = $1,
        updated_at = now(),
        version = version + 1 
where user_id = $2;

-- name: UpdateUsername :exec
update identity.users 
set 
    username = $2, 
    updated_at = now(),
    username_updated_at = now(),
    version = version + 1 
where user_id = $1;

-- name: ActivateUserEmail :one
update identity.users
    set 
        email_verified = true,
        updated_at = now(),
        version = version + 1    
where user_id = $1
    and version = $2
    returning email_verified;

-- name: UpdateUserPassword :exec
update identity.users
    set 
        password_hash = $1,
        has_local_password = $3,
        updated_at = now(),
        version = version + 1
where user_id = $2;

-- name: CheckEmailExists :one
select exists(
    select
        1
    from identity.users
    where email = $1
);

-- name: CheckPhoneExists :one
select exists(
select
    1
from identity.users
    where phone = $1
);

-- name: GetUserByID :one
select
    user_id,
    email,
    phone,
    first_name,
    username,
    last_name,
    email_verified,
    role
from identity.users
    where user_id = $1;

-- name: GetAllAdminUserIDs :many
select
    user_id
from identity.users
    where role = 'admin';

-- name: SetUserVerified :exec
update identity.users
    set email_verified = true, updated_at = now(),
    version = version + 1
where user_id = $1;

-- name: SetUserStatus :one
update identity.users 
    set status = $1,
    last_login = case when $1 = 'online'::identity.user_status then NOW() else last_login end
where user_id = $2
    returning *;

-- name: SetUserLastSeen :exec
update identity.users
set 
    last_seen = now(),
    status = 'offline'::identity.user_status 
where user_id = $1;

-- name: DeleteScsSession :exec
delete from identity.sessions where token = $1;

-- name: LinkUserSession :exec
insert into identity.user_sessions (user_id, token)
values ($1, $2)
on conflict (user_id, token) do nothing;

-- name: UnlinkUserSession :exec
delete from identity.user_sessions where token = $1;

-- name: CountUserSessions :one
select
    count(*) 
from identity.user_sessions 
    where user_id = $1;

-- name: DeleteAllUserSessions :exec
delete from identity.sessions
where token in (
    select token 
        from identity.user_sessions 
    where user_id = $1
);

-- name: GetUserActiveSessions :many
select
    us.token,
    us.created_at,
    s.expiry
from identity.user_sessions us
    join identity.sessions s
        on us.token = s.token
where us.user_id = $1
    and current_timestamp < s.expiry
order by us.created_at desc;

-- name: DeleteUserSession :exec
delete from identity.user_sessions 
    where user_id = $1 and token = $2;

-- name: EditUserByAdmin :one
update identity.users
    set first_name = coalesce($2, first_name),
    last_name = coalesce($3, last_name),
    gender = coalesce($4, gender),
    email = coalesce($5, email),
    phone = coalesce($6, phone),
    updated_at = now(),
    version = version + 1
where user_id = $1
    and version = $7
returning *;

-- name: SoftDeleteAndAnonymizeUser :exec
update identity.users
set 
    first_name = 'Deleted',
    last_name = 'User',
    username = 'deleted_' || substr(md5(random()::text), 1, 8),
    email = 'deleted_' || user_id::text || '@tutordue.local',
    phone = NULL,
    password_hash = 'DELETED',
    status = 'offline',
    is_deleted = true,
    updated_at = NOW(),
    version = version + 1
where user_id = $1;

-- name: DeleteUser :exec
delete
    from identity.users
where user_id = $1;

-- name: CreateStaffProfile :one
-- CreateStaffProfile inserts a staff profile for support/admin users
insert into identity.staff_profiles (
    user_id,
    department,
    can_verify_tutors,
    can_settle_disputes,
    can_refund_payments
)
values ($1, $2, $3, $4, $5)
    returning *;

-- name: GetStaffProfile :one
select
    user_id,
    department,
    can_verify_tutors,
    can_settle_disputes,
    can_refund_payments
from identity.staff_profiles 
    where user_id = $1
limit 1;

-- name: CreateStudentProfile :exec
insert into tutoring.student_profiles (student_id, level)
values ($1, $2);

-- name: GetStudentProfile :one
select
    student_id,
    level,
    grade_year,
    parent_contact,
    rating,
    created_at,
    version
from tutoring.student_profiles
    where student_id = $1;

-- name: UpdateStudentLevel :one
update tutoring.student_profiles
    set level = $2,
        version = version + 1
where student_id = $1
    returning *;

-- name: GetRandomSupportAgentID :one
-- Retrieves an available support agent to assign to a chat.
select user_id 
from identity.users
where role = 'support' 
    and status != 'blocked'
order by random() 
    limit 1;

-- name: CountStaffProfiles :one
select
    count(*)
from identity.users u
    join identity.staff_profiles sp
        on u.user_id = sp.user_id
where u.is_deleted = false
    and (sqlc.arg('search_term')::text = '' or (u.first_name || ' ' || u.last_name) ilike '%' || sqlc.arg('search_term')::text || '%');

-- name: ListStaffProfiles :many
select
    u.user_id, 
    u.first_name, 
    u.last_name, 
    u.email, 
    u.role, 
    sp.department, 
    sp.can_verify_tutors, 
    sp.can_settle_disputes, 
    sp.can_refund_payments
from identity.users u
    join identity.staff_profiles sp
        on u.user_id = sp.user_id
where u.is_deleted = false
    and (sqlc.arg('search_term')::text = ''
    or (u.first_name || ' ' || u.last_name) ilike '%' || sqlc.arg('search_term')::text || '%')
    and (
      sqlc.narg('cursor_last_name')::text is null or
      (u.last_name, u.first_name, u.user_id) > (sqlc.narg('cursor_last_name')::text, sqlc.narg('cursor_first_name')::text, sqlc.narg('cursor_id')::uuid)
  )
order by u.last_name asc, u.first_name asc, u.user_id asc
    limit sqlc.arg('limit_param')::int;

-- name: GetStaffProfileWithUser :one
select 
    u.user_id, u.first_name, u.last_name, u.role, 
    sp.department, sp.can_verify_tutors, sp.can_settle_disputes, sp.can_refund_payments
from identity.users u
    join identity.staff_profiles sp
        on u.user_id = sp.user_id
where u.user_id = $1
    and u.is_deleted = false
limit 1;

-- name: UpdateStaffPermissions :one
update identity.staff_profiles
set 
    department = $2,
    can_verify_tutors = $3,
    can_settle_disputes = $4,
    can_refund_payments = $5
where user_id = $1
    returning *;
