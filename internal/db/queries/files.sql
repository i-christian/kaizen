-- name: CreateFile :one
insert into media.files (
    file_name,
    file_path,
    mime_type,
    size_bytes,
    checksum,
    uploader_id,
    purpose,
    reference_id
) values (
    $1, $2, $3, $4, $5, $6, $7, $8
) returning *;

-- name: GetDuplicateFile :one
select
    file_id,
    checksum, 
    file_name,
    file_path,
    mime_type,
    size_bytes,
    uploader_id,
    purpose,
    is_deleted,
    reference_id,
    version,
    created_at,
    updated_at
from media.files
    where checksum = $1
        and uploader_id = $2
        and purpose = $3
        and reference_id = $4
        and is_deleted = false
limit 1;


-- name: GetFileByID :one
select
    file_id,
    checksum, 
    file_name,
    file_path,
    mime_type,
    size_bytes,
    uploader_id,
    purpose,
    reference_id,
    version
from media.files
    where file_id = $1
        and is_deleted = false
    limit 1;

-- name: GetUserFileIDs :many
-- This query is used to clean up user files on profile deletion
select
    file_id
from media.files
    where uploader_id = $1;

-- name: SoftDeleteFiles :exec
update media.files
    set is_deleted = true,
    deleted_at = now(),
    updated_at = now()
where uploader_id = $1
    and file_id = any(sqlc.arg('file_ids')::uuid[]);

-- name: SoftDeleteFilesByRefID :many
-- SoftDeleteByRefID batch sets multiple files from a domain specific ID to deleted, returning there files IDs. 
update media.files
    set is_deleted = true,
    deleted_at = now(),
    updated_at = now()
where purpose = any(sqlc.arg('purposes')::media.file_purpose[])
    and reference_id = $1
returning file_id;

-- name: SoftDeleteFilesByID :exec
-- SoftDeleteFilesByID sets files is_deleted flag = 'true', given fileIDs
update media.files
    set is_deleted = true,
    deleted_at = now(),
    updated_at = now()
where file_id = any(sqlc.arg('file_ids')::uuid[]);

-- name: SoftDeleteExpiredMedia :many
-- Soft deletes tutoring and assignment media files older than the specified age
update media.files
set is_deleted = true,
    deleted_at = now(),
    updated_at = now(),
    version = version + 1
where is_deleted = false
  and purpose in (
    'group_class_material', 
    'booking_attachment', 
    'assignment_instruction', 
    'assignment_solution'
  )
  and created_at < now() - (sqlc.arg('number_of_days')::int * interval '1 day') 
returning file_id;

-- name: GetExpiredDeletedFiles :many
select
    file_id,
    checksum, 
    file_name,
    file_path,
    mime_type
from media.files
    where is_deleted = true
        and deleted_at < now() - interval '7 days'
limit $1;

-- name: HardDeleteFiles :exec
delete from media.files
    where file_id = any(sqlc.arg('file_ids')::uuid[]);

