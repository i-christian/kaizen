-- name: CreateActionToken :exec
insert into identity.action_tokens(user_id, purpose, token_hash, expires_at, payload)
    values($1, $2, $3, $4, $5)
returning *; 

-- name: GetActionTokenForUser :one
select
    at.token_hash,
    at.used,
    at.expires_at,
    at.purpose,
    at.payload,
    u.email_verified,
    u.email,
    u.version,
    u.user_id
from identity.action_tokens at
    join identity.users u using (user_id)
where at.token_hash = $1
    and at.purpose = $2
    and at.expires_at > $3;

-- name: DeleteActionToken :exec
delete from identity.action_tokens
    where token_hash = $1
        and user_id = $2;


-- name: GetActiveSessionTokenByUserId :one
select
    token_hash,
    expires_at
from identity.action_tokens 
where user_id = $1 
    and purpose = $2 
    and expires_at > $3
    and used = false
limit 1;

-- name: CheckRecentActionToken :one
select exists (
    select 1 from identity.action_tokens
    where user_id = $1
        and purpose = $2
        and created_at > now() - interval '5 minutes'
);

