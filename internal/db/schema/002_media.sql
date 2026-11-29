-- +goose Up
CREATE SCHEMA IF NOT EXISTS media;

CREATE TYPE media.file_purpose AS ENUM (
    'therapist_credential',
    'therapist_intro_video',
    'session_attachment',
    'group_session_material',
    'care_note_attachment',
    'async_voice_note',
    'user_avatar'
);

CREATE TABLE media.files (
    file_id       UUID PRIMARY KEY DEFAULT uuidv7(),
    uploader_id   UUID NOT NULL REFERENCES identity.users(user_id),

    purpose       media.file_purpose NOT NULL,
    reference_id  UUID NOT NULL,

    file_name     TEXT NOT NULL,
    file_path     TEXT NOT NULL UNIQUE,
    mime_type     VARCHAR(100) NOT NULL,
    size_bytes    BIGINT NOT NULL,
    checksum      TEXT NOT NULL,

    is_deleted    BOOLEAN DEFAULT FALSE,
    version       INTEGER DEFAULT 1,

    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at    TIMESTAMPTZ
);

CREATE INDEX idx_files_routing ON media.files (purpose, reference_id);
CREATE INDEX idx_files_created_at_brin ON media.files USING BRIN (created_at);
CREATE INDEX idx_files_deduplication ON media.files (checksum, uploader_id, purpose, reference_id);

-- +goose Down
DROP SCHEMA IF EXISTS media CASCADE;
