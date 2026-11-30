-- name: ManageMonthlyPartition :exec
select bg_jobs.ensure_partition($1, 1);

-- name: InitCurrentPartition :exec
select bg_jobs.ensure_partition($1, 0);
