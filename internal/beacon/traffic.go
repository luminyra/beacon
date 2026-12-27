package beacon

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"log/slog"
	"net/http"
	"slices"
	"time"
)

func optedOut(r *http.Request) bool {
	return r.Header.Get("DNT") == "1" || r.Header.Get("Sec-GPC") == "1"
}

func (s *Service) redirect(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	t, err := s.resolve(ctx, r.PathValue("code"))
	if err != nil {
		return err
	}
	dst := t.campaign.Destination
	if !optedOut(r) && r.Method == "GET" {
		touch := code()
		dims := map[string]string{"campaign": t.campaign.ID, "placement": t.placement.ID, "channel": t.placement.Channel, "link": t.link.ID}
		if t.inviter != "" {
			dims["referral"] = "true"
		}
		// A tracking failure must not break an already resolved link.
		_, err = s.db.Exec(ctx, `WITH added AS (
 INSERT INTO beacon_touches(token,anon,app,env,dims,inviter) VALUES($1,$2,$3,$4,$5,$6)
 RETURNING app,env,token,occurred,anon)
 INSERT INTO beacon_delivery(app,env,id,touch,name,platform,occurred)
 SELECT app,env,anon||':redirect',token,'redirect','',occurred FROM added`,
			touch, "beacon_"+code(), t.app.ID, s.cfg.Env, dims, t.inviter)
		if err == nil {
			dst += "?bc=" + touch
		} else {
			slog.Warn("touch recording failed", "kind", errorType(err))
		}
	}
	http.Redirect(w, r, dst, http.StatusFound)
	return nil
}

func (s *Service) track(w http.ResponseWriter, r *http.Request) error {
	var in struct{ Touch, Event, Platform string }
	if read(r, &in) != nil || !codePattern.MatchString(in.Touch) || !tag.MatchString(in.Platform) {
		return invalid
	}
	if optedOut(r) {
		w.WriteHeader(204)
		return nil
	}
	ctx := r.Context()
	var app string
	err := s.db.QueryRow(ctx, `SELECT app FROM beacon_touches WHERE token=$1 AND env=$2 AND occurred>now()-interval '720 hours'`, in.Touch, s.cfg.Env).Scan(&app)
	if err != nil {
		return found(err)
	}
	a, err := s.app(app)
	if err != nil || !slices.Contains(a.Events, in.Event) {
		return invalid
	}
	_, err = s.db.Exec(ctx, `INSERT INTO beacon_delivery(app,env,id,touch,name,platform,occurred)
 SELECT app,env,anon||':'||$3,token,$3,$4,clock_timestamp() FROM beacon_touches
 WHERE token=$1 AND env=$2 ON CONFLICT DO NOTHING`, in.Touch, s.cfg.Env, in.Event, in.Platform)
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}

func (s *Service) user(w http.ResponseWriter, r *http.Request) error {
	id, err := s.verify(r)
	if err != nil {
		return err
	}
	a, err := s.app(id.AppID)
	if err != nil {
		return err
	}
	ctx := r.Context()
	switch r.URL.Path {
	case "/beacon/v1/share":
		var in struct{ Code string }
		if read(r, &in) != nil {
			return invalid
		}
		t, err := s.resolve(ctx, in.Code)
		if err != nil {
			return err
		}
		if t.app.ID != a.ID || t.inviter != "" || !t.link.Shareable {
			return missing
		}
		var token string
		err = s.db.QueryRow(ctx, `INSERT INTO beacon_shares(code,link,inviter) VALUES ($1,$2,$3)
 ON CONFLICT(link,inviter) DO UPDATE SET link=excluded.link RETURNING code`, code(), in.Code, id.UserID).Scan(&token)
		if err != nil {
			return err
		}
		return respond(w, 200, map[string]string{"code": token, "url": a.short(token)})
	case "/beacon/v1/forget":
		if err := s.forget(ctx, a.ID, id.UserID); err != nil {
			return err
		}
	case "/beacon/v1/bind":
		var in struct{ Touch string }
		if read(r, &in) != nil || !codePattern.MatchString(in.Touch) {
			return invalid
		}
		if !optedOut(r) {
			// Deliberately return the same response for unknown, self and already
			// claimed touches. A bearer cannot use this API to discover an inviter.
			_, err = s.db.Exec(ctx, `WITH claimed AS (
 UPDATE beacon_touches SET subject=$1,bound=clock_timestamp()
 WHERE token=$2 AND app=$3 AND env=$4 AND subject='' AND inviter<>$1 AND occurred>now()-interval '720 hours'
 RETURNING app,env,anon,token,bound)
 INSERT INTO beacon_delivery(app,env,id,touch,name,platform,occurred)
 SELECT app,env,anon||':login',token,'login','',bound FROM claimed`, id.UserID, in.Touch, a.ID, s.cfg.Env)
			if err != nil {
				return err
			}
		}
	}
	w.WriteHeader(204)
	return nil
}

// convert only accepts facts from a backend holding the app's private key.
// No identity is persisted for users with no matching, consented touch.
func (s *Service) convert(w http.ResponseWriter, r *http.Request) error {
	a, err := s.app(r.PathValue("app"))
	if err != nil || subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+a.ConversionKey)) != 1 {
		return unauthorized
	}
	var in struct {
		ID       string    `json:"id"`
		Subject  string    `json:"subject"`
		Event    string    `json:"event"`
		Occurred time.Time `json:"occurred_at"`
	}
	if read(r, &in) != nil || in.ID == "" || len(in.ID) > 256 || in.Subject == "" || len(in.Subject) > 128 || !slices.Contains(a.Conversions, in.Event) || in.Occurred.IsZero() || in.Occurred.After(time.Now().Add(time.Minute)) {
		return invalid
	}
	digest := sha256.Sum256([]byte(in.Event + "\x00" + in.ID))
	// Choose the touch as of the business event, even on a delayed delivery.
	_, err = s.db.Exec(r.Context(), `INSERT INTO beacon_delivery(app,env,id,touch,name,platform,occurred)
 SELECT app,env,$1,token,$2,'',$3 FROM beacon_touches
 WHERE subject=$4 AND app=$5 AND env=$6 AND occurred<=$3::timestamptz
 AND occurred>$3::timestamptz-interval '720 hours' AND occurred>now()-interval '720 hours'
 ORDER BY CASE WHEN $7='first' THEN occurred END ASC,occurred DESC,token LIMIT 1
 ON CONFLICT DO NOTHING`, "fact:"+hex.EncodeToString(digest[:]), in.Event, in.Occurred, in.Subject, a.ID, s.cfg.Env, a.Attribution)
	if err != nil {
		return err
	}
	w.WriteHeader(204)
	return nil
}
