-- +goose Up
CREATE TYPE support.ticket_status AS ENUM ('new', 'read', 'resolved');

CREATE TABLE support.tickets (
    ticket_id  UUID DEFAULT uuidv7(),
    name        VARCHAR(50) NOT NULL,
    email       VARCHAR(100) NOT NULL,
    subject     VARCHAR(100) NOT NULL,
    message     TEXT NOT NULL,
    status      support.ticket_status NOT NULL DEFAULT 'new',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    resolved_at TIMESTAMPTZ,
    PRIMARY KEY (created_at, ticket_id)
) PARTITION BY RANGE (created_at);

CREATE INDEX idx_tickets_status ON support.tickets(status);
CREATE INDEX idx_tickets_email ON support.tickets(email);

CREATE TABLE support.tickets_default PARTITION OF support.tickets DEFAULT;

-- +goose Down
DROP TABLE support.tickets;
DROP TYPE support.ticket_status;
