-- +goose Up
CREATE SCHEMA IF NOT EXISTS notes;

CREATE TYPE notes.note_visibility AS ENUM ('private_practitioner', 'shared_patient', 'shared_care_pod');
CREATE TYPE notes.checkin_status AS ENUM ('pending', 'completed', 'skipped');

CREATE TABLE notes.session_notes (
    note_id             UUID PRIMARY KEY DEFAULT uuidv7(),
    booking_id          UUID REFERENCES care.bookings(booking_id) ON DELETE SET NULL,
    therapist_id        UUID NOT NULL REFERENCES care.therapist_profiles(therapist_id) ON DELETE CASCADE,
    patient_id          UUID NOT NULL REFERENCES identity.users(user_id) ON DELETE CASCADE,
    pod_id              UUID REFERENCES care.care_pods(pod_id) ON DELETE SET NULL,
    triage_brief_id     UUID REFERENCES matching.triage_briefs(brief_id) ON DELETE SET NULL,

    visibility          notes.note_visibility NOT NULL DEFAULT 'private_practitioner',
    subjective          TEXT NOT NULL DEFAULT '',
    objective           TEXT NOT NULL DEFAULT '',
    assessment          TEXT NOT NULL DEFAULT '',
    plan                TEXT NOT NULL DEFAULT '',
    patient_summary     TEXT NOT NULL DEFAULT '',
    tags                TEXT[] NOT NULL DEFAULT '{}',

    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    version             INTEGER NOT NULL DEFAULT 1
);

CREATE INDEX idx_session_notes_booking ON notes.session_notes(booking_id) WHERE booking_id IS NOT NULL;
CREATE INDEX idx_session_notes_patient ON notes.session_notes(patient_id, created_at DESC);
CREATE INDEX idx_session_notes_therapist ON notes.session_notes(therapist_id, created_at DESC);
CREATE INDEX idx_session_notes_pod ON notes.session_notes(pod_id) WHERE pod_id IS NOT NULL AND visibility = 'shared_care_pod';

-- Between-session homework, mood/habit check-ins & action items
CREATE TABLE notes.action_checkins (
    checkin_id          UUID PRIMARY KEY DEFAULT uuidv7(),
    note_id             UUID REFERENCES notes.session_notes(note_id) ON DELETE CASCADE,
    patient_id          UUID NOT NULL REFERENCES identity.users(user_id) ON DELETE CASCADE,
    therapist_id        UUID NOT NULL REFERENCES care.therapist_profiles(therapist_id) ON DELETE CASCADE,

    title               VARCHAR(120) NOT NULL,
    instructions        TEXT NOT NULL DEFAULT '',
    cadence             VARCHAR(30) NOT NULL DEFAULT 'once',
    due_at              TIMESTAMPTZ,
    status              notes.checkin_status NOT NULL DEFAULT 'pending',
    mood_score          INTEGER CHECK (mood_score IS NULL OR mood_score BETWEEN 1 AND 10),
    response_text       TEXT,
    completed_at        TIMESTAMPTZ,
    reminder_sent       BOOLEAN NOT NULL DEFAULT FALSE,

    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_action_checkins_patient ON notes.action_checkins(patient_id, status, due_at);
CREATE INDEX idx_action_checkins_reminder ON notes.action_checkins(due_at) WHERE status = 'pending' AND reminder_sent = FALSE;

-- Post-session feedback & ratings (feeds ML ranking & therapist rating updates)
CREATE TABLE notes.reviews (
    review_id           UUID PRIMARY KEY DEFAULT uuidv7(),
    booking_id          UUID UNIQUE NOT NULL REFERENCES care.bookings(booking_id) ON DELETE CASCADE,
    patient_id          UUID NOT NULL REFERENCES identity.users(user_id) ON DELETE CASCADE,
    therapist_id        UUID NOT NULL REFERENCES care.therapist_profiles(therapist_id) ON DELETE CASCADE,

    rating              INTEGER NOT NULL CHECK (rating BETWEEN 1 AND 5),
    comment             VARCHAR(500),
    is_anonymous        BOOLEAN NOT NULL DEFAULT TRUE,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_reviews_therapist ON notes.reviews(therapist_id, created_at DESC);

-- +goose Down
DROP SCHEMA IF EXISTS notes CASCADE;
