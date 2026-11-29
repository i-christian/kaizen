-- +goose Up
CREATE SCHEMA IF NOT EXISTS messaging;

CREATE TYPE messaging.audit_action_type AS ENUM (
    'password_change', 'email_change', 'profile_update', 'account_creation',
    'account_deletion', 'login_success', 'login_failure', 'logout',
    'role_change', 'status_change', 'file_download', 'file_upload',
    'payment_submitted', 'payment_verified', 'payment_refund', 'payment_updated',
    'payouts_requested', 'payout_submitted', 'payout_refunded',
    'booking_created', 'booking_cancelled', 'booking_deleted', 'booking_completed',
    'availability_changed', 'moderation_flag', 'account_frozen', 'account_unfrozen',
    'session_finished', 'participant_joined', 'participant_kicked',
    'group_enrolled', 'group_unenrolled', 'dispute_created', 'dispute_resolved',
    'intake_submitted', 'match_generated', 'peer_post_flagged',
    'credit_transferred', 'triage_generated', 'care_pod_updated', 'action_checkin_completed'
);

CREATE TYPE messaging.notification_type AS ENUM (
    'payment_received', 'account_welcome', 'security_alert', 'generic',
    'payout_success', 'payout_failed', 'new_invoice',
    'booking_cancelled', 'booking_created', 'booking_reminder',
    'group_enrolled', 'group_unenrolled', 'dispute_opened', 'accountability_checkin',
    'async_message', 'action_checkin_due'
);

CREATE TYPE messaging.room_type AS ENUM (
    'direct', 'couples', 'support', 'booking', 'group',
    'peer_support', 'accountability', 'async_care', 'care_pod'
);

CREATE TYPE messaging.room_member_role AS ENUM ('member', 'moderator', 'therapist', 'support');
CREATE TYPE messaging.message_type AS ENUM ('text', 'voice_note', 'system');

CREATE TABLE messaging.rooms (
    room_id             UUID PRIMARY KEY DEFAULT uuidv7(),
    booking_id          UUID REFERENCES care.bookings(booking_id) ON DELETE SET NULL,
    pod_id              UUID REFERENCES care.care_pods(pod_id) ON DELETE SET NULL,
    enrollment_id       UUID REFERENCES care.care_group_enrollments(enrollment_id) ON DELETE SET NULL,
    title               VARCHAR(100),
    habit_tag           VARCHAR(60),
    is_anonymous        BOOLEAN NOT NULL DEFAULT FALSE,
    response_sla_hours  INTEGER,
    last_activity_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at          TIMESTAMPTZ,
    type                messaging.room_type NOT NULL DEFAULT 'direct'
);

CREATE INDEX idx_rooms_expires_at ON messaging.rooms(expires_at);
CREATE INDEX idx_rooms_type ON messaging.rooms(type);
CREATE INDEX idx_rooms_booking_id ON messaging.rooms(booking_id) WHERE booking_id IS NOT NULL;
CREATE INDEX idx_rooms_pod_id ON messaging.rooms(pod_id) WHERE pod_id IS NOT NULL;
CREATE INDEX idx_rooms_habit_tag ON messaging.rooms(habit_tag) WHERE habit_tag IS NOT NULL;

CREATE TABLE messaging.room_members (
    room_id         UUID NOT NULL REFERENCES messaging.rooms(room_id) ON DELETE CASCADE,
    user_id         UUID NOT NULL REFERENCES identity.users(user_id) ON DELETE CASCADE,
    member_role     messaging.room_member_role NOT NULL DEFAULT 'member',
    streak_days     INTEGER NOT NULL DEFAULT 0,
    last_checkin_at TIMESTAMPTZ,
    pinned_at       TIMESTAMPTZ,
    cleared_at      TIMESTAMPTZ,
    PRIMARY KEY (room_id, user_id)
);

CREATE TABLE messaging.messages (
    message_id          UUID PRIMARY KEY DEFAULT uuidv7(),
    room_id             UUID NOT NULL REFERENCES messaging.rooms(room_id) ON DELETE CASCADE,
    sender_id           UUID NOT NULL REFERENCES identity.users(user_id),
    reply_to_message_id UUID REFERENCES messaging.messages(message_id) ON DELETE SET NULL,
    message_type        messaging.message_type NOT NULL DEFAULT 'text',
    media_file_id       UUID REFERENCES media.files(file_id) ON DELETE SET NULL,
    checkin_type        VARCHAR(30),
    content             TEXT NOT NULL,
    sla_due_at          TIMESTAMPTZ,
    is_read             BOOLEAN DEFAULT FALSE,
    read_at             TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_messages_room_created ON messaging.messages(room_id, created_at DESC);
CREATE INDEX idx_messages_sla_due ON messaging.messages(sla_due_at) WHERE sla_due_at IS NOT NULL AND is_read = FALSE;

CREATE TABLE messaging.notifications (
    id          UUID DEFAULT uuidv7(),
    user_id     UUID NOT NULL REFERENCES identity.users(user_id) ON DELETE CASCADE,
    type        messaging.notification_type NOT NULL,
    message     TEXT NOT NULL,
    is_read     BOOLEAN NOT NULL DEFAULT FALSE,
    link        TEXT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (created_at, id)
) PARTITION BY RANGE (created_at);

CREATE INDEX idx_notifications_user_id ON messaging.notifications(user_id);
CREATE TABLE messaging.notifications_default PARTITION OF messaging.notifications DEFAULT;

CREATE TABLE messaging.audit_logs (
    log_id      UUID DEFAULT uuidv7(),
    actor_id    UUID REFERENCES identity.users(user_id) ON DELETE SET NULL,
    action_type messaging.audit_action_type NOT NULL,
    target_id   UUID,
    details     JSONB,
    ip_address  TEXT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (created_at, log_id)
) PARTITION BY RANGE (created_at);

CREATE INDEX idx_audit_actor ON messaging.audit_logs(actor_id);
CREATE INDEX idx_audit_entity ON messaging.audit_logs(action_type);
CREATE TABLE messaging.audit_logs_default PARTITION OF messaging.audit_logs DEFAULT;

-- +goose Down
DROP SCHEMA IF EXISTS messaging CASCADE;
