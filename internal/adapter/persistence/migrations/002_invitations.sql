CREATE TABLE beacon_invitations (
 app text NOT NULL, env text NOT NULL, id text NOT NULL, batch_id text NOT NULL,
 inviter text NOT NULL, admin boolean NOT NULL, creator text NOT NULL,
 code_hash text NOT NULL, code_hint text NOT NULL, max_uses integer NOT NULL CHECK(max_uses BETWEEN 1 AND 10000),
 created_at timestamptz NOT NULL, expires_at timestamptz NOT NULL,
 revoked_at timestamptz, revoked_by text, import_digest text,
 PRIMARY KEY(app,env,id), UNIQUE(app,env,code_hash)
);
CREATE INDEX beacon_invite_issuer ON beacon_invitations(app,env,inviter,id);
CREATE INDEX beacon_invite_batch ON beacon_invitations(app,env,batch_id,id);
CREATE TABLE beacon_reservations (
 app text NOT NULL, env text NOT NULL, id text NOT NULL, invite_id text NOT NULL, request_id text,
 created_at timestamptz NOT NULL, expires_at timestamptz NOT NULL,
 released_at timestamptz, confirmed_at timestamptz, subject text,
 PRIMARY KEY(app,env,id), UNIQUE(app,env,request_id), UNIQUE(app,env,subject),
 FOREIGN KEY(app,env,invite_id) REFERENCES beacon_invitations(app,env,id),
 CHECK (confirmed_at IS NULL OR released_at IS NULL)
);
CREATE INDEX beacon_invite_usage ON beacon_reservations(app,env,invite_id,id);
