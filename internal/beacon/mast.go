package beacon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Service) mast(ctx context.Context, a App, path string, request, response any) error {
	data, err := json.Marshal(request)
	if err != nil {
		return err
	}
	endpoint := strings.TrimRight(s.cfg.Mast, "/") + "/v1/apps/" + a.ID + "/" + path
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+a.MastKey)
	res, err := s.client.Do(r)
	if err != nil {
		return downstream
	}
	defer res.Body.Close()
	if res.StatusCode == 400 {
		return invalid
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(response) != nil {
		return downstream
	}
	return nil
}

func (s *Service) funnel(w http.ResponseWriter, r *http.Request, a App) error {
	var q struct {
		Campaign    string    `json:"campaign"`
		Referral    string    `json:"referral,omitempty"`
		Channel     string    `json:"channel"`
		Placement   string    `json:"placement"`
		Link        string    `json:"link"`
		Start       time.Time `json:"startTime"`
		End         time.Time `json:"endTime"`
		Steps       []string  `json:"steps"`
		Env         string    `json:"env"`
		Source      string    `json:"source"`
		Attribution string    `json:"attribution"`
	}
	if read(r, &q) != nil {
		return invalid
	}
	q.Env, q.Source = s.cfg.Env, "beacon"
	if q.Attribution == "" {
		q.Attribution = a.Attribution
	}
	var result struct {
		Steps []struct {
			Name    string `json:"name"`
			Count   int64  `json:"count"`
			Unique  int64  `json:"unique"`
			Reached int64  `json:"reached"`
		} `json:"steps"`
	}
	if err := s.mast(r.Context(), a, "metrics:funnel", q, &result); err != nil {
		return err
	}
	return respond(w, 200, result)
}

type delivery struct {
	id, name, platform, anon, subject string
	occurred                          time.Time
	dims                              map[string]string
}

func (s *Service) send(ctx context.Context, a App, d delivery) error {
	if d.name == "login" {
		var res struct{ Linked bool }
		if err := s.mast(ctx, a, "identities:alias", map[string]string{"anonymousId": d.anon, "subjectId": d.subject}, &res); err != nil {
			return err
		}
		if !res.Linked {
			return downstream
		}
	}
	if d.platform != "" {
		d.dims["platform"] = d.platform
	}
	props, _ := json.Marshal(d.dims)
	item := map[string]any{"eventId": "beacon:" + s.cfg.Env + ":" + d.id, "name": d.name, "env": s.cfg.Env,
		"source": "beacon", "anonymousId": d.anon, "occurredAt": d.occurred, "propertiesJson": string(props)}
	if d.name == "login" || strings.HasPrefix(d.id, "fact:") {
		item["subjectId"] = d.subject
	}
	var res struct{ Accepted, Deduplicated, Rejected int }
	if err := s.mast(ctx, a, "events:ingest", map[string]any{"events": []any{item}}, &res); err != nil {
		return err
	}
	if res.Accepted+res.Deduplicated != 1 || res.Rejected != 0 {
		return downstream
	}
	return nil
}

// Lease one record without holding a transaction during the HTTP call.
// A crash releases it on timeout. Mast deduplicates the stable event ID.
func (s *Service) flush(ctx context.Context, a App) (bool, error) {
	var d delivery
	err := s.db.QueryRow(ctx, `WITH picked AS (
 SELECT app,env,id FROM beacon_delivery WHERE app=$1 AND env=$2 AND due<=now()
 ORDER BY due,occurred LIMIT 1 FOR UPDATE SKIP LOCKED)
 UPDATE beacon_delivery d SET attempts=attempts+1,due=now()+interval '30 seconds' * (1 << least(d.attempts,6))
 FROM picked p,beacon_touches t WHERE (d.app,d.env,d.id)=(p.app,p.env,p.id) AND d.touch=t.token
 RETURNING d.id,d.name,d.platform,d.occurred,t.anon,t.subject,t.dims`, a.ID, s.cfg.Env).Scan(&d.id, &d.name, &d.platform, &d.occurred, &d.anon, &d.subject, &d.dims)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err = s.send(ctx, a, d); err != nil {
		return true, err
	}
	_, err = s.db.Exec(ctx, `UPDATE beacon_delivery SET due=NULL WHERE app=$1 AND env=$2 AND id=$3`, a.ID, s.cfg.Env, d.id)
	return true, err
}

func (s *Service) Run(ctx context.Context) {
	purge := time.NewTimer(0)
	defer purge.Stop()
	for ctx.Err() == nil {
		select {
		case <-purge.C:
			if _, err := s.db.Exec(ctx, `DELETE FROM beacon_touches WHERE env=$1 AND occurred<=now()-interval '720 hours'`, s.cfg.Env); err != nil {
				slog.Warn("touch expiry failed")
			}
			purge.Reset(time.Hour)
		default:
		}
		active := false
		for _, a := range s.cfg.Apps {
			ok, err := s.flush(ctx, a)
			if err != nil {
				slog.Warn("analytics delivery deferred", "app", a.ID, "kind", errorType(err))
				continue
			}
			active = active || ok
		}
		if !active {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}
