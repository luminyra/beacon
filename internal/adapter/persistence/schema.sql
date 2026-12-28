-- One installation can serve many applications. Every reference is scoped.
CREATE TABLE IF NOT EXISTS beacon_resources (
  app text NOT NULL, env text NOT NULL, kind text NOT NULL, id text PRIMARY KEY,
  body jsonb NOT NULL, creator text NOT NULL, editor text NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS beacon_catalog ON beacon_resources(app,env,created_at);
CREATE INDEX IF NOT EXISTS beacon_catalog_page ON beacon_resources(app,env,kind,created_at,id);
CREATE TABLE IF NOT EXISTS beacon_shares (
  code text PRIMARY KEY, link text NOT NULL REFERENCES beacon_resources(id),
  inviter text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE(link,inviter)
);
CREATE TABLE IF NOT EXISTS beacon_touches (
  token text PRIMARY KEY, anon text NOT NULL UNIQUE, app text NOT NULL, env text NOT NULL,
  dims jsonb NOT NULL, inviter text NOT NULL, subject text NOT NULL DEFAULT '',
  occurred timestamptz NOT NULL DEFAULT clock_timestamp(), bound timestamptz
);
CREATE INDEX IF NOT EXISTS beacon_subject ON beacon_touches(app,env,subject,occurred);
CREATE INDEX IF NOT EXISTS beacon_inviter ON beacon_touches(app,env,inviter) WHERE inviter<>'';
CREATE INDEX IF NOT EXISTS beacon_expiry ON beacon_touches(occurred);
-- The same record also deduplicates retries while the touch is alive.
CREATE TABLE IF NOT EXISTS beacon_delivery (
  app text NOT NULL, env text NOT NULL, id text NOT NULL,
  touch text NOT NULL REFERENCES beacon_touches(token) ON DELETE CASCADE,
  name text NOT NULL, platform text NOT NULL, occurred timestamptz NOT NULL,
  due timestamptz DEFAULT now(), attempts int NOT NULL DEFAULT 0,
  PRIMARY KEY(app,env,id)
);
CREATE INDEX IF NOT EXISTS beacon_due ON beacon_delivery(env,due) WHERE due IS NOT NULL;
CREATE INDEX IF NOT EXISTS beacon_touch_delivery ON beacon_delivery(touch);

-- Activation is scoped to a deployment and an explicitly prepared app. Keep
-- the original delegation and actor, never a downstream credential.
CREATE TABLE IF NOT EXISTS beacon_enrollments (
  issuer text NOT NULL, env text NOT NULL, app text NOT NULL,
  admin_app text NOT NULL, admin_role text NOT NULL,
  enrolled_by text NOT NULL, enrolled_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY(issuer,env,app)
);
