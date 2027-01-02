package campaign

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"regexp"
	"strings"
	"time"
)

const inviteAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

var prefixPattern = regexp.MustCompile("^[A-Z0-9]{1,16}$")

func validInvitationKeys(apps []App) bool {
	keys := map[string]bool{}
	for _, a := range apps {
		keys[a.ConversionKey] = true
		keys[a.MastKey] = true
		for _, k := range a.WardWebhookSecrets {
			keys[k] = true
		}
	}
	for _, a := range apps {
		if a.InvitationPrefix != "" && !prefixPattern.MatchString(a.InvitationPrefix) {
			return false
		}
		for _, k := range []string{a.InvitationKey, a.InvitationServiceKey} {
			if k == "" {
				continue
			}
			if len(k) < 32 || strings.ContainsAny(k, " \t\r\n") || keys[k] {
				return false
			}
			keys[k] = true
		}
	}
	return true
}

func (a App) CheckInvitationKey(header string, service bool) bool {
	k := a.InvitationKey
	if service {
		k = a.InvitationServiceKey
	}
	return k != "" && subtle.ConstantTimeCompare([]byte(header), []byte("Bearer "+k)) == 1
}

type InvitationScope struct{ App, Env string }
type Invitation struct {
	ID            string    `json:"id"`
	BatchID       string    `json:"batchId"`
	InviterID     string    `json:"inviterId"`
	Admin         bool      `json:"admin"`
	Code          string    `json:"code,omitempty"`
	CodeHint      string    `json:"codeHint"`
	MaxUses       int       `json:"maxUses"`
	UsedCount     int       `json:"usedCount"`
	ReservedCount int       `json:"reservedCount"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"createdAt"`
	ExpiresAt     time.Time `json:"expiresAt"`
}
type Reservation struct {
	Admin         bool   `json:"admin"`
	ReservationID string `json:"reservationId"`
	InviterID     string `json:"inviterId"`
	InviteID      string `json:"inviteId"`
}
type Redemption struct {
	ReservationID string     `json:"reservationId"`
	UserID        string     `json:"userId"`
	Status        string     `json:"status"`
	CreatedAt     time.Time  `json:"createdAt"`
	ExpiresAt     time.Time  `json:"expiresAt"`
	ConfirmedAt   *time.Time `json:"confirmedAt,omitempty"`
}

// Invitee is a user who registered with an invitation.
type Invitee struct {
	InviteID    string    `json:"inviteId"`
	UserID      string    `json:"userId"`
	ConfirmedAt time.Time `json:"confirmedAt"`
}
type InvitationPage[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"nextCursor"`
	BatchID    string `json:"batchId,omitempty"`
}
type InviteFilter struct {
	InviterID string `json:"inviterId"`
	Limit     int    `json:"limit"`
	Cursor    string `json:"cursor"`
	BatchID   string `json:"batchId"`
}

type IssueInvitations struct {
	Count      int       `json:"count"`
	InviterID  string    `json:"inviterId"`
	MaxUses    int       `json:"maxUses"`
	Admin      bool      `json:"admin"`
	TTLSeconds int64     `json:"ttlSeconds"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

func (v *IssueInvitations) Prepare(now time.Time) error {
	if v.Count < 1 || v.Count > 100 || len(v.InviterID) > 256 || (!v.Admin && (v.InviterID == "" || v.Count != 1)) {
		return ErrInvalid
	}
	maxUses, maxDays := 10, 7
	if v.Admin {
		maxUses, maxDays = 10000, 90
	}
	if v.MaxUses == 0 {
		v.MaxUses = 1
	}
	if v.MaxUses < 1 || v.MaxUses > maxUses {
		return ErrInvalid
	}
	if v.ExpiresAt.IsZero() {
		if v.TTLSeconds == 0 {
			v.TTLSeconds = 72 * 3600
		}
		if v.TTLSeconds < 3600 || v.TTLSeconds > int64(maxDays*86400) {
			return ErrInvalid
		}
		v.ExpiresAt = now.Add(time.Duration(v.TTLSeconds) * time.Second)
	}
	if !v.ExpiresAt.After(now) || v.ExpiresAt.After(now.Add(time.Duration(maxDays)*24*time.Hour)) {
		return ErrInvalid
	}
	return nil
}

// Prefixed deployments preserve existing five-symbol codes and SHA-256 digests.
// Other deployments issue twelve symbols without a prefix.
func (a App) NewInvitationCode() string {
	n, prefix := 12, ""
	if a.InvitationPrefix != "" {
		n, prefix = 5, a.InvitationPrefix+"-"
	}
	b := make([]byte, 0, n)
	var buf [24]byte
	for len(b) < n {
		_, _ = rand.Read(buf[:])
		for _, x := range buf {
			if x < 248 && len(b) < n {
				b = append(b, inviteAlphabet[int(x)%len(inviteAlphabet)])
			}
		}
	}
	return prefix + string(b)
}
func (a App) InvitationHash(raw string) (string, error) {
	code := strings.ToUpper(strings.NewReplacer("-", "", " ", "", "_", "", "\t", "").Replace(raw))
	n, prefix := 12, ""
	if a.InvitationPrefix != "" {
		n, prefix = 5, a.InvitationPrefix+"-"
		if len(code) > n {
			code = strings.TrimPrefix(code, a.InvitationPrefix)
		}
	}
	if len(code) != n || strings.ContainsFunc(code, func(r rune) bool { return !strings.ContainsRune(inviteAlphabet, r) }) {
		return "", ErrInvalid
	}
	digest := sha256.Sum256([]byte(prefix + code))
	return hex.EncodeToString(digest[:]), nil
}

type LegacyInvitation struct {
	ID          string    `json:"id"`
	InviterID   string    `json:"inviterId"`
	Admin       bool      `json:"admin"`
	CodeHash    string    `json:"codeHash"`
	CodeHint    string    `json:"codeHint"`
	MaxUses     int       `json:"maxUses"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
	Revoked     bool      `json:"revoked"`
	Redemptions []struct {
		UserID      string    `json:"userId"`
		ConfirmedAt time.Time `json:"confirmedAt"`
	} `json:"redemptions"`
}

func (i LegacyInvitation) Validate() error {
	raw, err := hex.DecodeString(i.CodeHash)
	if err != nil || len(raw) != 32 || len(i.CodeHint) != 2 || !ValidAppID(i.ID) || i.InviterID == "" || len(i.InviterID) > 256 || i.MaxUses < 1 || i.MaxUses > 10000 || len(i.Redemptions) > i.MaxUses || i.CreatedAt.IsZero() || !i.ExpiresAt.After(i.CreatedAt) {
		return ErrInvalid
	}
	for _, r := range i.Redemptions {
		if r.UserID == "" || r.UserID == i.InviterID || len(r.UserID) > 256 || r.ConfirmedAt.IsZero() {
			return ErrInvalid
		}
	}
	return nil
}
