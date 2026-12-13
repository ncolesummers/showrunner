-- name: QueueBox :one
INSERT INTO boxes (crawler_id, tier, queued_at)
VALUES ($1, $2, $3)
RETURNING id;

-- name: QueuedBoxes :many
SELECT id, tier, queued_at
FROM boxes
WHERE crawler_id = $1 AND released_at IS NULL
ORDER BY queued_at DESC;
