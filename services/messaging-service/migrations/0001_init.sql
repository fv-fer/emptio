-- +goose Up
-- The messaging schema: conversations, their messages, attachments and read state,
-- plus the projection the chat freeze reads.
--
-- listing_reservations here is NOT the reservation: that row lives in listings-service.
-- This is one row per listing whose meaning is its deadline, rebuilt from
-- listings.reservation_changed, and a read that fails allows the write (docs/adr/0001).
--
CREATE TABLE conversations (
    id          text NOT NULL,
    listing_id  text NOT NULL,
    buyer_id    text NOT NULL,
    seller_id   text NOT NULL,
    created_at  timestamp with time zone NOT NULL,
    CONSTRAINT conversations_listing_id_buyer_id_key UNIQUE (listing_id, buyer_id),
    CONSTRAINT conversations_pkey PRIMARY KEY (id)
);

CREATE TABLE listing_reservations (
    listing_id      text NOT NULL,
    reservation_id  text NOT NULL,
    buyer_id        text NOT NULL,
    seller_id       text NOT NULL,
    ends_at         timestamp with time zone NOT NULL,
    updated_at      timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT listing_reservations_pkey PRIMARY KEY (listing_id)
);

CREATE TABLE attachments (
    id               text NOT NULL,
    conversation_id  text NOT NULL,
    type             text NOT NULL,
    keys             jsonb NOT NULL,
    content_type     text NOT NULL,
    created_at       timestamp with time zone NOT NULL,
    CONSTRAINT attachments_pkey PRIMARY KEY (id),
    CONSTRAINT attachments_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES conversations(id)
);

CREATE TABLE conversation_reads (
    conversation_id  text NOT NULL,
    user_id          text NOT NULL,
    last_read_at     timestamp with time zone NOT NULL,
    CONSTRAINT conversation_reads_pkey PRIMARY KEY (conversation_id, user_id),
    CONSTRAINT conversation_reads_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES conversations(id)
);

CREATE TABLE messages (
    id               text NOT NULL,
    conversation_id  text NOT NULL,
    sender_id        text NOT NULL,
    text             text NOT NULL,
    kind             text DEFAULT 'text'::text NOT NULL,
    listing_id       text,
    attachment_id    text,
    created_at       timestamp with time zone NOT NULL,
    CONSTRAINT messages_pkey PRIMARY KEY (id),
    CONSTRAINT messages_attachment_id_fkey FOREIGN KEY (attachment_id) REFERENCES attachments(id),
    CONSTRAINT messages_conversation_id_fkey FOREIGN KEY (conversation_id) REFERENCES conversations(id)
);

CREATE INDEX idx_attachments_conversation ON attachments USING btree (conversation_id);
CREATE INDEX idx_conversations_participant ON conversations USING btree (buyer_id);
CREATE INDEX idx_conversations_seller ON conversations USING btree (seller_id);
CREATE INDEX idx_messages_conversation ON messages USING btree (conversation_id, created_at);
CREATE INDEX idx_messaging_reservations_ends ON listing_reservations USING btree (ends_at);

-- +goose Down

DROP TABLE IF EXISTS messages;
DROP TABLE IF EXISTS conversation_reads;
DROP TABLE IF EXISTS attachments;
DROP TABLE IF EXISTS listing_reservations;
DROP TABLE IF EXISTS conversations;
