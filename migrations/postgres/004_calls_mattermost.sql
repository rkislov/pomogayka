CREATE TABLE IF NOT EXISTS call_logs (
 id TEXT PRIMARY KEY,
 tenant_id TEXT NOT NULL REFERENCES tenants(id),
 agent_id TEXT NOT NULL REFERENCES users(id),
 client_id TEXT REFERENCES users(id),
 ticket_id TEXT REFERENCES tickets(id),
 direction TEXT NOT NULL CHECK(direction IN ('inbound','outbound')),
 phone TEXT NOT NULL,
 status TEXT NOT NULL DEFAULT 'ringing',
 started_at TEXT NOT NULL,
 answered_at TEXT,
 ended_at TEXT,
 duration_seconds INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_calls_tenant_time ON call_logs(tenant_id, started_at);
CREATE INDEX IF NOT EXISTS idx_calls_client ON call_logs(tenant_id, client_id);
CREATE INDEX IF NOT EXISTS idx_calls_ticket ON call_logs(tenant_id, ticket_id);
CREATE TABLE IF NOT EXISTS mattermost_links (
 tenant_id TEXT NOT NULL REFERENCES tenants(id),
 user_id TEXT NOT NULL REFERENCES users(id),
 mattermost_user_id TEXT NOT NULL,
 PRIMARY KEY(tenant_id, mattermost_user_id),
 UNIQUE(tenant_id, user_id)
);
CREATE TABLE IF NOT EXISTS mattermost_link_codes (
 code_hash TEXT PRIMARY KEY,
 tenant_id TEXT NOT NULL REFERENCES tenants(id),
 user_id TEXT NOT NULL REFERENCES users(id),
 expires_at TEXT NOT NULL
);
