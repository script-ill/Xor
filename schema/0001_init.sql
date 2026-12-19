CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE companies (
    id   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ DEFAULT now()
);

CREATE TABLE assets (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id UUID NOT NULL REFERENCES companies(id),
    kind       TEXT NOT NULL CHECK (kind IN ('root_domain','subdomain','ip','service','app','endpoint')),
    parent_id  UUID REFERENCES assets(id),
    value      TEXT NOT NULL,
    status     TEXT NOT NULL DEFAULT 'untested' CHECK (status IN ('untested','testing','tested')),
    created_at TIMESTAMPTZ DEFAULT now(),
    UNIQUE (company_id, kind, value)
);

CREATE TABLE tasks (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    company_id    UUID NOT NULL REFERENCES companies(id),
    name          TEXT NOT NULL,
    goal          TEXT NOT NULL,
    status        TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','wrapup','done','timeout','failed')),
    budget_tokens INT NOT NULL DEFAULT 0,
    budget_turns  INT NOT NULL DEFAULT 0,
    used_tokens   INT NOT NULL DEFAULT 0,
    used_turns    INT NOT NULL DEFAULT 0,
    created_at    TIMESTAMPTZ DEFAULT now()
);

CREATE TABLE intents (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id    UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    parent_id  UUID REFERENCES intents(id),
    title      TEXT NOT NULL,
    rationale  TEXT,
    asset_ids  UUID[] NOT NULL DEFAULT '{}',
    status     TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','done','failed')),
    created_at TIMESTAMPTZ DEFAULT now()
);

CREATE TABLE facts (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id    UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    intent_id  UUID REFERENCES intents(id),
    content    TEXT NOT NULL,
    confidence TEXT NOT NULL DEFAULT 'medium' CHECK (confidence IN ('low','medium','high')),
    created_at TIMESTAMPTZ DEFAULT now()
);

CREATE TABLE evidence (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id      UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    req_method   TEXT, req_url TEXT, req_headers JSONB, req_body TEXT,
    resp_status  INT,  resp_headers JSONB, resp_body TEXT,
    created_at   TIMESTAMPTZ DEFAULT now()
);

CREATE TABLE findings (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    task_id     UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    intent_id   UUID REFERENCES intents(id),
    title       TEXT NOT NULL,
    description TEXT,
    severity    TEXT NOT NULL DEFAULT 'medium' CHECK (severity IN ('info','low','medium','high','critical')),
    poe_level   TEXT NOT NULL DEFAULT 'none' CHECK (poe_level IN ('none','suspected','proven')),
    evidence_id UUID REFERENCES evidence(id),
    asset_id    UUID REFERENCES assets(id),
    status      TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open','verified','fixed','false_positive')),
    created_at  TIMESTAMPTZ DEFAULT now()
);

CREATE TABLE events (
    id         BIGSERIAL PRIMARY KEY,
    task_id    UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    payload    JSONB NOT NULL,
    created_at TIMESTAMPTZ DEFAULT now()
);

CREATE INDEX ON intents (task_id, status);
CREATE INDEX ON events (task_id, id);
CREATE INDEX ON findings (task_id);
