-- +goose Up
CREATE SCHEMA IF NOT EXISTS care;

CREATE TYPE care.booking_status AS ENUM (
    'pending', 'awaiting_payment', 'confirmed', 'completed', 'cancelled', 'disputed', 'settled'
);
CREATE TYPE care.therapist_profile_status AS ENUM ('unstarted', 'pending', 'verified');
CREATE TYPE care.care_format AS ENUM ('individual', 'couples', 'group');
CREATE TYPE care.group_type AS ENUM ('recurring_plan', 'async_tier', 'couples_cohort', 'support_group');
CREATE TYPE care.group_status AS ENUM ('draft', 'active', 'completed', 'cancelled');
CREATE TYPE care.enrollment_status AS ENUM ('active', 'suspended', 'cancelling', 'cancelled', 'transferred');
CREATE TYPE care.participant_role AS ENUM ('primary_patient', 'partner', 'member');
CREATE TYPE care.care_discipline AS ENUM ('mental_health', 'nutrition', 'fitness', 'wellness_coaching');

CREATE TABLE care.patient_profiles (
    patient_id          UUID PRIMARY KEY REFERENCES identity.users(user_id) ON DELETE CASCADE,
    emergency_contact   VARCHAR(120),
    is_minor            BOOLEAN NOT NULL DEFAULT FALSE,
    guardian_contact    VARCHAR(120),
    rating              NUMERIC(3, 2) NOT NULL DEFAULT 0.0 CHECK (rating >= 0 AND rating <= 5.0),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    version             INTEGER NOT NULL DEFAULT 1
);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION care.fn_ensure_user_is_patient()
RETURNS TRIGGER AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM identity.users WHERE user_id = NEW.patient_id AND role = 'patient') THEN
        RAISE EXCEPTION 'User ID % is not assigned the "patient" role.', NEW.patient_id;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_validate_patient_role
    BEFORE INSERT OR UPDATE ON care.patient_profiles
    FOR EACH ROW EXECUTE FUNCTION care.fn_ensure_user_is_patient();

CREATE TABLE care.therapist_profiles (
    therapist_id        UUID PRIMARY KEY REFERENCES identity.users(user_id) ON DELETE CASCADE,
    status              care.therapist_profile_status NOT NULL DEFAULT 'unstarted',
    primary_discipline  care.care_discipline NOT NULL DEFAULT 'mental_health',
    license_number      VARCHAR(100),
    bio                 VARCHAR(500),
    intro_video_file_id UUID REFERENCES media.files(file_id) ON DELETE SET NULL,
    supported_formats   care.care_format[] NOT NULL DEFAULT ARRAY['individual']::care.care_format[],
    offers_free_trial   BOOLEAN NOT NULL DEFAULT FALSE,
    free_trial_minutes  INTEGER NOT NULL DEFAULT 20,
    session_rate        NUMERIC(10, 2) NOT NULL CHECK (session_rate >= 0),
    couples_rate        NUMERIC(10, 2) CHECK (couples_rate IS NULL OR couples_rate >= 0),
    on_demand_rate      NUMERIC(10, 2) CHECK (on_demand_rate IS NULL OR on_demand_rate >= 0),
    accepting_clients   BOOLEAN NOT NULL DEFAULT TRUE,
    is_available_now    BOOLEAN NOT NULL DEFAULT FALSE,
    available_now_since TIMESTAMPTZ,
    rating              NUMERIC(3, 2) NOT NULL DEFAULT 0.0 CHECK (rating >= 0 AND rating <= 5.0),
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    version             INTEGER NOT NULL DEFAULT 1
);

CREATE INDEX idx_therapist_profiles_verified
    ON care.therapist_profiles(therapist_id)
    WHERE status = 'verified' AND accepting_clients = TRUE;

CREATE INDEX idx_therapist_profiles_available_now
    ON care.therapist_profiles(primary_discipline, available_now_since)
    WHERE status = 'verified' AND accepting_clients = TRUE AND is_available_now = TRUE;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION care.fn_ensure_user_is_therapist()
RETURNS TRIGGER AS $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM identity.users WHERE user_id = NEW.therapist_id AND role = 'therapist') THEN
        RAISE EXCEPTION 'User ID % is not assigned the "therapist" role.', NEW.therapist_id;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_validate_therapist_role
    BEFORE INSERT OR UPDATE ON care.therapist_profiles
    FOR EACH ROW EXECUTE FUNCTION care.fn_ensure_user_is_therapist();

CREATE TABLE care.therapist_credentials (
    credential_id   UUID PRIMARY KEY DEFAULT uuidv7(),
    therapist_id    UUID NOT NULL REFERENCES care.therapist_profiles(therapist_id) ON DELETE CASCADE,
    credential_type VARCHAR(80) NOT NULL,
    file_id         UUID NOT NULL REFERENCES media.files(file_id) ON DELETE CASCADE,
    status          care.therapist_profile_status NOT NULL DEFAULT 'pending',
    rejection_reason TEXT,
    verified_at     TIMESTAMPTZ,
    uploaded_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE care.availability (
    availability_id UUID PRIMARY KEY DEFAULT uuidv7(),
    therapist_id    UUID NOT NULL REFERENCES care.therapist_profiles(therapist_id) ON DELETE CASCADE,
    timezone        VARCHAR(50) NOT NULL DEFAULT 'Africa/Blantyre',
    day_of_week     INTEGER NOT NULL CHECK (day_of_week BETWEEN 0 AND 6),
    start_time      TIME NOT NULL,
    end_time        TIME NOT NULL,
    CONSTRAINT check_time_order CHECK (end_time > start_time)
);

CREATE INDEX idx_availability_therapist ON care.availability(therapist_id);

-- Collaborative Care Pods (Multi-disciplinary or multi-practitioner care circles)
CREATE TABLE care.care_pods (
    pod_id              UUID PRIMARY KEY DEFAULT uuidv7(),
    primary_patient_id  UUID NOT NULL REFERENCES identity.users(user_id) ON DELETE CASCADE,
    title               VARCHAR(100) NOT NULL DEFAULT 'My Care Team',
    is_active           BOOLEAN NOT NULL DEFAULT TRUE,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_care_pods_patient ON care.care_pods(primary_patient_id) WHERE is_active = TRUE;

CREATE TABLE care.care_pod_members (
    pod_id          UUID NOT NULL REFERENCES care.care_pods(pod_id) ON DELETE CASCADE,
    therapist_id    UUID NOT NULL REFERENCES care.therapist_profiles(therapist_id) ON DELETE CASCADE,
    discipline      care.care_discipline NOT NULL DEFAULT 'mental_health',
    can_view_notes  BOOLEAN NOT NULL DEFAULT TRUE,
    is_lead         BOOLEAN NOT NULL DEFAULT FALSE,
    added_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (pod_id, therapist_id)
);

-- Recurring Plans, Async Tiers & Guided Groups
CREATE TABLE care.care_groups (
    group_id            UUID PRIMARY KEY DEFAULT uuidv7(),
    therapist_id        UUID NOT NULL REFERENCES care.therapist_profiles(therapist_id) ON DELETE CASCADE,
    title               VARCHAR(80) NOT NULL,
    description         VARCHAR(500),
    care_format         care.care_format NOT NULL DEFAULT 'individual',
    group_type          care.group_type NOT NULL DEFAULT 'recurring_plan',
    included_credits    INTEGER NOT NULL DEFAULT 4 CHECK (included_credits >= 0),
    response_sla_hours  INTEGER,
    max_capacity        INTEGER NOT NULL CHECK (max_capacity >= 1),
    price               NUMERIC(10, 2) NOT NULL CHECK (price >= 0),
    billing_interval    INTERVAL NOT NULL DEFAULT '1 month'::interval,
    status              care.group_status NOT NULL DEFAULT 'draft',
    timezone            VARCHAR(50) NOT NULL DEFAULT 'Africa/Blantyre',
    start_date          DATE NOT NULL,
    end_date            DATE,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at          TIMESTAMPTZ,
    version             INTEGER NOT NULL DEFAULT 1
);

CREATE INDEX idx_care_groups_active ON care.care_groups(start_date) WHERE status = 'active' AND deleted_at IS NULL;
CREATE INDEX idx_care_groups_therapist ON care.care_groups(therapist_id) WHERE deleted_at IS NULL;

CREATE TABLE care.care_group_schedules (
    schedule_id         UUID PRIMARY KEY DEFAULT uuidv7(),
    group_id            UUID NOT NULL REFERENCES care.care_groups(group_id) ON DELETE CASCADE,
    day_of_week         INTEGER NOT NULL CHECK (day_of_week BETWEEN 0 AND 6),
    start_time          TIME NOT NULL,
    duration_minutes    INTEGER NOT NULL CHECK (duration_minutes > 0)
);

CREATE TABLE care.care_group_sessions (
    session_id          UUID PRIMARY KEY DEFAULT uuidv7(),
    group_id            UUID NOT NULL REFERENCES care.care_groups(group_id) ON DELETE CASCADE,
    scheduled_at        TIMESTAMPTZ NOT NULL,
    duration_minutes    INTEGER NOT NULL CHECK (duration_minutes > 0),
    status              care.booking_status NOT NULL DEFAULT 'confirmed',
    slot                TSTZRANGE GENERATED ALWAYS AS (
        tstzrange(
            scheduled_at,
            ((scheduled_at AT TIME ZONE 'UTC') + make_interval(mins => duration_minutes)) AT TIME ZONE 'UTC'
        )
    ) STORED,
    CONSTRAINT no_overlapping_group_sessions EXCLUDE USING gist (
        group_id WITH =,
        slot WITH &&
    ) WHERE (status != 'cancelled')
);

CREATE TABLE care.care_group_session_files (
    session_id  UUID NOT NULL REFERENCES care.care_group_sessions(session_id) ON DELETE CASCADE,
    file_id     UUID NOT NULL REFERENCES media.files(file_id) ON DELETE CASCADE,
    PRIMARY KEY (session_id, file_id)
);

CREATE TABLE care.care_group_enrollments (
    enrollment_id                   UUID PRIMARY KEY DEFAULT uuidv7(),
    group_id                        UUID NOT NULL REFERENCES care.care_groups(group_id) ON DELETE CASCADE,
    patient_id                      UUID NOT NULL REFERENCES identity.users(user_id) ON DELETE CASCADE,
    pod_id                          UUID REFERENCES care.care_pods(pod_id) ON DELETE SET NULL,
    status                          care.enrollment_status NOT NULL DEFAULT 'active',
    remaining_credits               INTEGER NOT NULL DEFAULT 0 CHECK (remaining_credits >= 0),
    transferred_from_enrollment_id  UUID REFERENCES care.care_group_enrollments(enrollment_id) ON DELETE SET NULL,
    enrolled_at                     TIMESTAMPTZ NOT NULL DEFAULT now(),
    next_billing_at                 TIMESTAMPTZ,
    auto_renew                      BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at                      TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT unique_active_group_enrollment UNIQUE (group_id, patient_id)
) WITH (fillfactor = 95);

CREATE INDEX idx_enrollments_status ON care.care_group_enrollments(status);
CREATE INDEX idx_enrollments_expiry ON care.care_group_enrollments(next_billing_at) WHERE status = 'cancelling';
CREATE INDEX idx_enrollments_billing ON care.care_group_enrollments(next_billing_at) WHERE status = 'active' AND auto_renew = TRUE;

-- 1-on-1, Couples & On-Demand Bookings
CREATE TABLE care.bookings (
    booking_id          UUID PRIMARY KEY DEFAULT uuidv7(),
    primary_patient_id  UUID NOT NULL REFERENCES identity.users(user_id),
    therapist_id        UUID NOT NULL REFERENCES care.therapist_profiles(therapist_id),
    group_id            UUID REFERENCES care.care_groups(group_id) ON DELETE SET NULL,
    enrollment_id       UUID REFERENCES care.care_group_enrollments(enrollment_id) ON DELETE SET NULL,
    pod_id              UUID REFERENCES care.care_pods(pod_id) ON DELETE SET NULL,
    care_format         care.care_format NOT NULL DEFAULT 'individual',
    is_on_demand        BOOLEAN NOT NULL DEFAULT FALSE,

    topic               VARCHAR(80) NOT NULL,
    notes_summary       TEXT NOT NULL DEFAULT '',

    scheduled_at        TIMESTAMPTZ NOT NULL,
    duration_minutes    INTEGER NOT NULL CHECK (duration_minutes > 0),
    price               NUMERIC(10, 2) NOT NULL CHECK (price >= 0),
    is_free_trial       BOOLEAN NOT NULL DEFAULT FALSE,
    status              care.booking_status NOT NULL DEFAULT 'pending',

    created_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT now(),
    deleted_at          TIMESTAMPTZ,
    version             INTEGER NOT NULL DEFAULT 1,
    reminder_sent       BOOLEAN NOT NULL DEFAULT FALSE,

    slot TSTZRANGE GENERATED ALWAYS AS (
        tstzrange(
            scheduled_at,
            ((scheduled_at AT TIME ZONE 'UTC') + make_interval(mins => duration_minutes)) AT TIME ZONE 'UTC'
        )
    ) STORED,

    CONSTRAINT exclude_overlapping_therapist_bookings EXCLUDE USING gist (
        therapist_id WITH =,
        slot WITH &&
    ) WHERE (status NOT IN ('cancelled', 'disputed') AND deleted_at IS NULL),

    CONSTRAINT no_overlapping_primary_patient_slots EXCLUDE USING gist (
        primary_patient_id WITH =,
        slot WITH &&
    ) WHERE (status != 'cancelled' AND deleted_at IS NULL)
) WITH (fillfactor = 85);

CREATE TABLE care.booking_participants (
    booking_id      UUID NOT NULL REFERENCES care.bookings(booking_id) ON DELETE CASCADE,
    user_id         UUID NOT NULL REFERENCES identity.users(user_id) ON DELETE CASCADE,
    role            care.participant_role NOT NULL DEFAULT 'primary_patient',
    consented_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (booking_id, user_id)
);

CREATE INDEX idx_booking_participants_user ON care.booking_participants(user_id);

CREATE UNIQUE INDEX idx_one_free_trial_per_therapist
    ON care.bookings (primary_patient_id, therapist_id)
    WHERE (is_free_trial = TRUE AND status != 'cancelled' AND deleted_at IS NULL);
CREATE INDEX idx_bookings_patient ON care.bookings(primary_patient_id) WHERE deleted_at IS NULL;
CREATE INDEX idx_bookings_therapist ON care.bookings(therapist_id) WHERE deleted_at IS NULL;
CREATE INDEX idx_bookings_active
    ON care.bookings(therapist_id, scheduled_at)
    WHERE status IN ('pending', 'awaiting_payment', 'confirmed', 'disputed') AND deleted_at IS NULL;
CREATE INDEX idx_bookings_pending_reminder
    ON care.bookings (scheduled_at)
    WHERE (reminder_sent = FALSE AND status = 'confirmed' AND deleted_at IS NULL);

CREATE TABLE care.booking_files (
    booking_id  UUID NOT NULL REFERENCES care.bookings(booking_id) ON DELETE CASCADE,
    file_id     UUID NOT NULL REFERENCES media.files(file_id) ON DELETE CASCADE,
    PRIMARY KEY (booking_id, file_id)
);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION care.prevent_cross_table_overlaps()
RETURNS trigger AS $$
BEGIN
    IF TG_TABLE_NAME = 'bookings' THEN
        IF NEW.deleted_at IS NOT NULL OR NEW.status IN ('cancelled', 'disputed') THEN
            RETURN NEW;
        END IF;

        IF EXISTS (
            SELECT 1
            FROM care.care_group_sessions s
            JOIN care.care_groups g ON s.group_id = g.group_id
            WHERE g.therapist_id = NEW.therapist_id
              AND g.deleted_at IS NULL
              AND s.slot && NEW.slot
              AND s.status != 'cancelled'
        ) THEN
            RAISE EXCEPTION 'Therapist has a group/recurring session scheduled during this time.';
        END IF;
    ELSIF TG_TABLE_NAME = 'care_group_sessions' THEN
        IF NEW.status = 'cancelled' THEN
            RETURN NEW;
        END IF;

        IF EXISTS (
            SELECT 1
            FROM care.bookings b
            JOIN care.care_groups g ON NEW.group_id = g.group_id
            WHERE b.therapist_id = g.therapist_id
              AND g.deleted_at IS NULL
              AND b.slot && NEW.slot
              AND b.status NOT IN ('cancelled', 'disputed')
              AND b.deleted_at IS NULL
        ) THEN
            RAISE EXCEPTION 'Therapist has an individual/couples booking during this session.';
        END IF;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_check_booking_overlap
    BEFORE INSERT OR UPDATE ON care.bookings
    FOR EACH ROW EXECUTE FUNCTION care.prevent_cross_table_overlaps();

CREATE TRIGGER trg_check_group_session_overlap
    BEFORE INSERT OR UPDATE ON care.care_group_sessions
    FOR EACH ROW EXECUTE FUNCTION care.prevent_cross_table_overlaps();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION care.enforce_group_capacity()
RETURNS trigger AS $$
DECLARE
    current_count INTEGER;
    max_cap       INTEGER;
BEGIN
    IF NEW.status IN ('active', 'suspended', 'cancelling') THEN
        SELECT max_capacity INTO max_cap
        FROM care.care_groups
        WHERE group_id = NEW.group_id AND deleted_at IS NULL FOR UPDATE;

        IF max_cap IS NULL THEN
            RAISE EXCEPTION 'Care group/plan does not exist or has been deleted.';
        END IF;

        SELECT COUNT(*) INTO current_count
        FROM care.care_group_enrollments
        WHERE group_id = NEW.group_id
          AND status IN ('active', 'suspended', 'cancelling')
          AND (TG_OP = 'INSERT' OR enrollment_id != NEW.enrollment_id);

        IF current_count >= max_cap THEN
            RAISE EXCEPTION 'Care group/plan capacity has been reached.';
        END IF;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_enforce_group_capacity
    BEFORE INSERT OR UPDATE ON care.care_group_enrollments
    FOR EACH ROW EXECUTE FUNCTION care.enforce_group_capacity();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION care.prevent_blueprint_overlaps()
RETURNS trigger AS $$
BEGIN
    IF TG_TABLE_NAME = 'availability' THEN
        IF EXISTS (
            SELECT 1
            FROM care.care_group_schedules cgs
            JOIN care.care_groups cg ON cgs.group_id = cg.group_id
            WHERE cg.therapist_id = NEW.therapist_id
              AND cg.deleted_at IS NULL
              AND cgs.day_of_week = NEW.day_of_week
              AND cgs.start_time < NEW.end_time
              AND (cgs.start_time + make_interval(mins => cgs.duration_minutes)) > NEW.start_time
        ) THEN
            RAISE EXCEPTION 'Availability overlaps with an existing recurring group schedule.';
        END IF;
    ELSIF TG_TABLE_NAME = 'care_group_schedules' THEN
        IF EXISTS (
            SELECT 1
            FROM care.availability a
            JOIN care.care_groups cg ON NEW.group_id = cg.group_id
            WHERE a.therapist_id = cg.therapist_id
              AND cg.deleted_at IS NULL
              AND a.day_of_week = NEW.day_of_week
              AND a.start_time < (NEW.start_time + make_interval(mins => NEW.duration_minutes))
              AND a.end_time > NEW.start_time
        ) THEN
            RAISE EXCEPTION 'Recurring group schedule overlaps with existing availability.';
        END IF;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

CREATE TRIGGER trg_check_blueprint_overlap_avail
    BEFORE INSERT OR UPDATE ON care.availability
    FOR EACH ROW EXECUTE FUNCTION care.prevent_blueprint_overlaps();

CREATE TRIGGER trg_check_blueprint_overlap_group
    BEFORE INSERT OR UPDATE ON care.care_group_schedules
    FOR EACH ROW EXECUTE FUNCTION care.prevent_blueprint_overlaps();

-- +goose Down
DROP SCHEMA IF EXISTS care CASCADE;

