-- +goose Up
CREATE SCHEMA IF NOT EXISTS bg_jobs;

CREATE TYPE bg_jobs.cleanup_counts AS (
    action_tokens_deleted int,
    notifications_deleted int,
    audit_logs_deleted int,
    payment_tracks_deleted int,
    files_purged int,
    escrow_holds_deleted int,
    rooms_deleted int,
    tickets_deleted int,
    messages_purged int
);

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION bg_jobs.run_all_cleanups()
RETURNS bg_jobs.cleanup_counts AS $$
DECLARE
    v_action_tokens_deleted int;
    v_notifications_deleted int;
    v_audit_logs_deleted int;
    v_payment_tracks_deleted int;
    v_files_purged int;
    v_escrow_holds_deleted int;
    v_rooms_deleted int;
    v_tickets_deleted int;
    v_messages_purged int;
BEGIN
    DELETE FROM identity.action_tokens WHERE expires_at < NOW();
    GET DIAGNOSTICS v_action_tokens_deleted = ROW_COUNT;

    DELETE FROM payments.track_payments WHERE expires_at < NOW();
    GET DIAGNOSTICS v_payment_tracks_deleted = ROW_COUNT;

    DELETE FROM wallet.escrow_holds WHERE status = 'released' AND updated_at < NOW() - INTERVAL '30 days';
    GET DIAGNOSTICS v_escrow_holds_deleted = ROW_COUNT;

    SELECT count(*) INTO v_files_purged FROM media.files WHERE is_deleted = true AND deleted_at < NOW() - INTERVAL '7 days';

    DELETE FROM messaging.rooms WHERE expires_at < NOW();
    GET DIAGNOSTICS v_rooms_deleted = ROW_COUNT;

    DELETE FROM messaging.messages m
    WHERE NOT EXISTS (
        SELECT 1 FROM messaging.room_members rm
        WHERE rm.room_id = m.room_id
        AND (rm.cleared_at IS NULL OR rm.cleared_at < m.created_at)
    );
    GET DIAGNOSTICS v_messages_purged = ROW_COUNT;

    SELECT bg_jobs.drop_old_partitions('messaging.notifications', 2) INTO v_notifications_deleted;
    
    SELECT bg_jobs.drop_old_partitions('messaging.audit_logs', 3) INTO v_audit_logs_deleted;

    SELECT bg_jobs.drop_old_partitions('support.tickets', 6) INTO v_tickets_deleted;

    RETURN ROW(
        v_action_tokens_deleted,
        v_notifications_deleted,
        v_audit_logs_deleted,
        v_payment_tracks_deleted,
        v_files_purged,
        v_escrow_holds_deleted,
        v_rooms_deleted,
        v_tickets_deleted,
        v_messages_purged
    )::bg_jobs.cleanup_counts;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION bg_jobs.ensure_partition(table_name TEXT, month_offset INTEGER DEFAULT 0)
RETURNS void AS $$
DECLARE
    -- Calculate target month based on the offset (0 = this month, 1 = next month)
    target_month DATE := date_trunc('month', now() + (month_offset || ' month')::interval);
    target_schema TEXT := split_part(table_name, '.', 1);
    base_table TEXT := split_part(table_name, '.', 2);
    
    partition_name TEXT := base_table || '_y' || to_char(target_month, 'YYYY') || '_m' || to_char(target_month, 'MM');
    
    start_date TEXT := to_char(target_month, 'YYYY-MM-DD');
    end_date TEXT := to_char(target_month + interval '1 month', 'YYYY-MM-DD');
BEGIN
    IF NOT EXISTS (
        SELECT 1 
        FROM pg_class c
        JOIN pg_namespace n ON n.oid = c.relnamespace
        WHERE n.nspname = target_schema 
          AND c.relname = partition_name
    ) THEN
        EXECUTE format('CREATE TABLE %I.%I PARTITION OF %s FOR VALUES FROM (%L) TO (%L)', 
                       target_schema, partition_name, table_name, start_date, end_date);
    END IF;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION bg_jobs.drop_old_partitions(target_table TEXT, retention_months INTEGER)
RETURNS INTEGER AS $$
DECLARE
    partition_record RECORD;
    cutoff_date DATE;
    dropped_count INTEGER := 0;
    schema_name TEXT := split_part(target_table, '.', 1);
    base_table TEXT := split_part(target_table, '.', 2);
BEGIN
    cutoff_date := date_trunc('month', now() - (retention_months || ' months')::interval);

    FOR partition_record IN
        SELECT child.relname AS partition_name
        FROM pg_inherits
        JOIN pg_class parent ON pg_inherits.inhparent = parent.oid
        JOIN pg_class child ON pg_inherits.inhrelid = child.oid
        JOIN pg_namespace n ON parent.relnamespace = n.oid
        WHERE n.nspname = schema_name 
          AND parent.relname = base_table
          AND child.relname != base_table || '_default'
    LOOP
        IF partition_record.partition_name ~ '_y[0-9]{4}_m[0-9]{2}$' THEN
            DECLARE
                partition_date DATE;
            BEGIN
                partition_date := to_date(substring(partition_record.partition_name from '_y([0-9]{4}_m[0-9]{2})$'), 'YYYY_mMM');
                
                IF partition_date < cutoff_date THEN
                    EXECUTE format('DROP TABLE %I.%I', schema_name, partition_record.partition_name);
                    dropped_count := dropped_count + 1;
                END IF;
            EXCEPTION WHEN OTHERS THEN
                -- Skip unparseable partitions
            END;
        END IF;
    END LOOP;

    RETURN dropped_count;
END;
$$ LANGUAGE plpgsql;
-- +goose StatementEnd


-- +goose Down
DROP SCHEMA IF EXISTS bg_jobs CASCADE;
DROP TYPE IF EXISTS bg_jobs.cleanup_counts;
