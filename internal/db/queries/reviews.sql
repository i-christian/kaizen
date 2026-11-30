-- name: InsertReview :one
-- inserts a new review into the database using the polymorphic routing engine.
insert into reviews.reviews (
    reviewer_id,
    rating,
    comment,
    target_type,
    target_id,
    context_type,
    context_id
) values (
    sqlc.arg('reviewer_id'),
    sqlc.arg('rating'),
    sqlc.narg('comment'),
    sqlc.arg('target_type'), -- e.g., 'tutor', 'student', 'product'
    sqlc.arg('target_id'),
    sqlc.narg('context_type'), -- e.g., 'booking', 'purchase', 'assignment'
    sqlc.narg('context_id')
)
returning 
    review_id, reviewer_id, rating, comment, 
    target_type, target_id, context_type, context_id, created_at;

-- name: GetReviewsByTutor :many
-- retrieves all reviews targeting a specific tutor with reviewer profile metadata.
select 
    r.review_id, r.rating, r.comment, r.created_at,
    u.first_name, u.last_name 
from reviews.reviews r
    join identity.users u
        on r.reviewer_id = u.user_id
where r.target_type = 'tutor'::reviews.target_type
    and r.target_id = sqlc.arg('tutor_id')
order by r.created_at desc;

-- name: HasUserReviewedBooking :one
-- checks if a specific user has already left a review within a specific booking context.
select exists (
    select 1 from reviews.reviews 
    where reviewer_id = sqlc.arg('reviewer_id') 
        and context_type = 'booking'::reviews.context_type
        and context_id = sqlc.arg('booking_id')
);

-- name: HasUserReviewedAssignment :one
-- checks if a specific user has already left a review within a specific assignment context.
select exists (
    select 1 from reviews.reviews 
    where reviewer_id = sqlc.arg('reviewer_id') 
        and context_type = 'assignment'::reviews.context_type
        and context_id = sqlc.arg('assignment_id')
);

-- name: HasUserReviewedProduct :one
-- checks if a buyer has already reviewed a product directly or via their purchase context.
select exists (
    select 1 from reviews.reviews
    where reviewer_id = sqlc.arg('reviewer_id')
        and target_type = 'product'::reviews.target_type
        and target_id = sqlc.arg('product_id')
);
