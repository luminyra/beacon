package campaign

import "errors"

// Domain sentinel errors. Messages are part of Beacon's public HTTP contract.
var (
	ErrInvitationConflict = errors.New("invitation conflict")
	ErrInvalid            = errors.New("invalid request")
	ErrConflict           = errors.New("enrollment conflicts with the deployment configuration")
	ErrUnavailable        = errors.New("unavailable")
	ErrForbidden          = errors.New("forbidden")
	ErrUnauthorized       = errors.New("unauthorized")
	ErrDownstream         = errors.New("analytics unavailable")
)

// IsRefusal reports whether err is a caller-side domain refusal (4xx) rather
// than a server or downstream failure.
func IsRefusal(err error) bool {
	return errors.Is(err, ErrInvitationConflict) || errors.Is(err, ErrInvalid) ||
		errors.Is(err, ErrConflict) ||
		errors.Is(err, ErrUnavailable) ||
		errors.Is(err, ErrForbidden) ||
		errors.Is(err, ErrUnauthorized)
}
