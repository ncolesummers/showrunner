-- +goose Up
CREATE TABLE boxes (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    crawler_id uuid NOT NULL,
    tier text NOT NULL,
    queued_at timestamptz NOT NULL,
    released_at timestamptz
);
