-- Everything here except chats, settings, interests, digests, schedules and the journals can be rebuilt from the
-- archive: hdctl reindex.

CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- The chats the owner asked for. chat_id is unknown until the collector resolves the reference.
CREATE TABLE chats (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    ref         text        NOT NULL UNIQUE,
    chat_id     bigint UNIQUE,
    title       text        NOT NULL DEFAULT '',
    username    text        NOT NULL DEFAULT '',
    kind        text        NOT NULL DEFAULT '',
    enabled     boolean     NOT NULL DEFAULT true,
    -- Only a local model may read such a chat.
    local_only  boolean     NOT NULL DEFAULT false,
    lang_hint   text        NOT NULL DEFAULT '',
    tags        text[]      NOT NULL DEFAULT '{}',
    -- Found in the archive, not added by the owner.
    discovered  boolean     NOT NULL DEFAULT false,
    -- Deleted by the owner: the archive stays, the indexer passes it by.
    removed     boolean     NOT NULL DEFAULT false,
    phase       text        NOT NULL DEFAULT '',
    last_msg_id bigint      NOT NULL DEFAULT 0,
    problem     text        NOT NULL DEFAULT '',
    added_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE messages (
    chat_id    bigint      NOT NULL,
    msg_id     bigint      NOT NULL,
    date       timestamptz NOT NULL,
    edit_date  timestamptz,
    deleted_at timestamptz,
    sender_id  bigint,
    text       text        NOT NULL DEFAULT '',
    media_text text        NOT NULL DEFAULT '',
    link_text  text        NOT NULL DEFAULT '',
    reply_to   bigint,
    topic_id   bigint,
    grouped_id bigint,
    forwarded  boolean     NOT NULL DEFAULT false,
    service    text,
    link       text,
    views      integer     NOT NULL DEFAULT 0,
    forwards   integer     NOT NULL DEFAULT 0,
    reactions  integer     NOT NULL DEFAULT 0,
    lang       text        NOT NULL DEFAULT '',
    -- 0 means the text is too short to compare.
    text_hash  bigint      NOT NULL DEFAULT 0,
    simhash    bigint      NOT NULL DEFAULT 0,
    indexed_at timestamptz NOT NULL DEFAULT now(),
    tsv        tsvector GENERATED ALWAYS AS (
        to_tsvector(
            CASE lang
                WHEN 'ru' THEN 'russian'::regconfig
                WHEN 'es' THEN 'spanish'::regconfig
                WHEN 'en' THEN 'english'::regconfig
                ELSE 'simple'::regconfig
            END,
            text || ' ' || media_text || ' ' || link_text
        )
    ) STORED,
    PRIMARY KEY (chat_id, msg_id)
);

CREATE INDEX messages_date ON messages (date);
CREATE INDEX messages_chat_date ON messages (chat_id, date);
CREATE INDEX messages_reply ON messages (chat_id, reply_to) WHERE reply_to IS NOT NULL;
CREATE INDEX messages_text_hash ON messages (text_hash) WHERE text_hash <> 0;
CREATE INDEX messages_tsv ON messages USING gin (tsv);
CREATE INDEX messages_trgm ON messages USING gin (text gin_trgm_ops);
-- Texts within 3 bits of each other share at least one of four 16-bit bands.
CREATE INDEX messages_sim0 ON messages ((simhash & 65535)) WHERE simhash <> 0;
CREATE INDEX messages_sim1 ON messages (((simhash >> 16) & 65535)) WHERE simhash <> 0;
CREATE INDEX messages_sim2 ON messages (((simhash >> 32) & 65535)) WHERE simhash <> 0;
CREATE INDEX messages_sim3 ON messages (((simhash >> 48) & 65535)) WHERE simhash <> 0;

CREATE TABLE message_media (
    chat_id      bigint NOT NULL,
    msg_id       bigint NOT NULL,
    type         text   NOT NULL,
    mime         text   NOT NULL DEFAULT '',
    file_name    text   NOT NULL DEFAULT '',
    size         bigint NOT NULL DEFAULT 0,
    duration     integer NOT NULL DEFAULT 0,
    path         text   NOT NULL DEFAULT '',   -- relative to the archive; empty until it is downloaded
    sha256       text   NOT NULL DEFAULT '',
    status       text   NOT NULL DEFAULT 'absent'
        CHECK (status IN ('absent', 'pending', 'done', 'failed', 'skipped')),
    PRIMARY KEY (chat_id, msg_id)
);
CREATE INDEX message_media_sha ON message_media (sha256) WHERE sha256 <> '';
CREATE INDEX message_media_status ON message_media (status, type);

-- One file is processed once, however many messages carry it.
CREATE TABLE media_blobs (
    sha256       text PRIMARY KEY,
    status       text        NOT NULL,
    text         text        NOT NULL DEFAULT '',
    description  text        NOT NULL DEFAULT '',
    model        text        NOT NULL DEFAULT '',
    error        text        NOT NULL DEFAULT '',
    processed_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE links (
    url_hash   text PRIMARY KEY,
    url        text NOT NULL,
    final_url  text NOT NULL DEFAULT '',
    domain     text NOT NULL DEFAULT '',
    status     text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'done', 'failed', 'skipped')),
    title      text NOT NULL DEFAULT '',
    text       text NOT NULL DEFAULT '',
    lang       text NOT NULL DEFAULT '',
    error      text NOT NULL DEFAULT '',
    fetched_at timestamptz
);

CREATE TABLE message_links (
    chat_id  bigint NOT NULL,
    msg_id   bigint NOT NULL,
    url_hash text   NOT NULL,
    PRIMARY KEY (chat_id, msg_id, url_hash)
);
CREATE INDEX message_links_url ON message_links (url_hash);

-- How far each part of the archive has been read.
CREATE TABLE index_parts (
    chat_id  bigint NOT NULL,
    part     text   NOT NULL,
    read_to  bigint NOT NULL,          -- bytes
    tail_sum text   NOT NULL,          -- of the last bytes before read_to: tells an append from a rewrite
    PRIMARY KEY (chat_id, part)
);

-- One vector per message, over its text with the text of its media and links.
CREATE TABLE embeddings (
    chat_id  bigint        NOT NULL,
    msg_id   bigint        NOT NULL,
    model    text          NOT NULL,
    text_sum text          NOT NULL,   -- md5 of the embedded text
    vec      halfvec(1024) NOT NULL,
    PRIMARY KEY (chat_id, msg_id)
);
CREATE INDEX embeddings_vec ON embeddings USING hnsw (vec halfvec_cosine_ops);

CREATE TABLE interests (
    name        text PRIMARY KEY,
    description text   NOT NULL DEFAULT '',
    positive    text[] NOT NULL DEFAULT '{}',
    negative    text[] NOT NULL DEFAULT '{}',
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE relevance (
    chat_id  bigint NOT NULL,
    msg_id   bigint NOT NULL,
    interest text   NOT NULL REFERENCES interests (name) ON DELETE CASCADE,
    score    real   NOT NULL,
    PRIMARY KEY (chat_id, msg_id, interest)
);

-- Topic clusters of a period, built by the enricher.
CREATE TABLE topics (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    period_from timestamptz NOT NULL,
    period_to   timestamptz NOT NULL,
    label       text        NOT NULL,
    keywords    text[]      NOT NULL DEFAULT '{}',
    size        integer     NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX topics_period ON topics (period_from, period_to);

CREATE TABLE message_topics (
    topic_id bigint NOT NULL REFERENCES topics (id) ON DELETE CASCADE,
    chat_id  bigint NOT NULL,
    msg_id   bigint NOT NULL,
    score    real   NOT NULL,          -- closeness to the centre of the cluster
    PRIMARY KEY (topic_id, chat_id, msg_id)
);
CREATE INDEX message_topics_msg ON message_topics (chat_id, msg_id);

-- Copies point to the earliest message with the same or nearly the same text.
CREATE TABLE duplicates (
    chat_id       bigint   NOT NULL,
    msg_id        bigint   NOT NULL,
    first_chat_id bigint   NOT NULL,
    first_msg_id  bigint   NOT NULL,
    distance      smallint NOT NULL,   -- differing bits of the simhash, 0 for the same text
    PRIMARY KEY (chat_id, msg_id)
);
CREATE INDEX duplicates_first ON duplicates (first_chat_id, first_msg_id);

-- Discussions: chains of replies.
CREATE TABLE threads (
    chat_id  bigint      NOT NULL,
    root_id  bigint      NOT NULL,
    msgs     integer     NOT NULL,
    authors  integer     NOT NULL,
    first_at timestamptz NOT NULL,
    last_at  timestamptz NOT NULL,
    PRIMARY KEY (chat_id, root_id)
);
CREATE INDEX threads_last ON threads (last_at);

CREATE TABLE thread_members (
    chat_id bigint NOT NULL,
    msg_id  bigint NOT NULL,
    root_id bigint NOT NULL,
    PRIMARY KEY (chat_id, msg_id)
);
CREATE INDEX thread_members_root ON thread_members (chat_id, root_id);

-- Only the most frequent terms of a day in a chat.
CREATE TABLE term_daily (
    day     date    NOT NULL,
    chat_id bigint  NOT NULL,
    term    text    NOT NULL,
    count   integer NOT NULL,
    PRIMARY KEY (day, chat_id, term)
);
CREATE INDEX term_daily_term ON term_daily (term, day);

-- Days of chats whose statistics are out of date.
CREATE TABLE analytics_dirty (
    chat_id bigint NOT NULL,
    day     date   NOT NULL,
    PRIMARY KEY (chat_id, day)
);

CREATE TABLE digests (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    period_from   timestamptz NOT NULL,
    period_to     timestamptz NOT NULL,
    target        text        NOT NULL DEFAULT '',
    status        text        NOT NULL DEFAULT 'draft'
        CHECK (status IN ('draft', 'approved', 'published', 'rejected')),
    title         text        NOT NULL DEFAULT '',
    items         jsonb       NOT NULL DEFAULT '[]',
    model         text        NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now(),
    decided_at    timestamptz,
    published_ids bigint[]    NOT NULL DEFAULT '{}'
);

CREATE TABLE digest_feedback (
    digest_id bigint      NOT NULL REFERENCES digests (id) ON DELETE CASCADE,
    item      integer     NOT NULL,
    verdict   smallint    NOT NULL CHECK (verdict IN (-1, 1)),
    at        timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (digest_id, item)
);

CREATE TABLE answers (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    question   text        NOT NULL,
    answer     text        NOT NULL,
    citations  jsonb       NOT NULL DEFAULT '[]',
    model      text        NOT NULL DEFAULT '',
    rating     smallint    NOT NULL DEFAULT 0 CHECK (rating IN (-1, 0, 1)),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE schedules (
    name        text PRIMARY KEY,
    cron        text    NOT NULL,
    enabled     boolean NOT NULL DEFAULT true,
    misfire     text    NOT NULL DEFAULT 'skip' CHECK (misfire IN ('skip', 'run_once')),
    last_run_at timestamptz,
    next_run_at timestamptz
);

CREATE TABLE settings (
    key   text PRIMARY KEY,
    value jsonb NOT NULL
);

CREATE TABLE heartbeats (
    service    text PRIMARY KEY,
    at         timestamptz NOT NULL,
    started_at timestamptz NOT NULL,
    details    jsonb NOT NULL DEFAULT '{}'
);

CREATE TABLE audit_log (
    id     bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at     timestamptz NOT NULL DEFAULT now(),
    actor  text  NOT NULL,
    action text  NOT NULL,
    params jsonb NOT NULL DEFAULT '{}',
    result text  NOT NULL DEFAULT 'ok'
);

CREATE TABLE failed_jobs (
    id      bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at      timestamptz NOT NULL DEFAULT now(),
    service text  NOT NULL,
    subject text  NOT NULL,
    event   jsonb NOT NULL,
    error   text  NOT NULL
);

-- Events are written in the transaction that causes them and sent afterwards, so none is lost.
CREATE TABLE outbox (
    id      bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    subject text  NOT NULL,
    event   jsonb NOT NULL
);
