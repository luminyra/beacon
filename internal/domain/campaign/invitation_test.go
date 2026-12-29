package campaign

import (
	"strings"
	"testing"
)

func TestInvitationSecretIsolation(t *testing.T) {
	a := App{InvitationKey: strings.Repeat("a", 32), InvitationServiceKey: strings.Repeat("b", 32)}
	if !validInvitationKeys([]App{a}) || !(a.CheckInvitationKey("Bearer "+a.InvitationKey, false)) || a.CheckInvitationKey("Bearer "+a.InvitationKey, true) || (App{}).CheckInvitationKey("Bearer ", false) {
		t.Fatal("failed credential separation")
	}
	for _, other := range []App{{ConversionKey: a.InvitationKey}, {InvitationKey: a.InvitationServiceKey}, {InvitationServiceKey: a.InvitationKey}, {InvitationKey: "short"}, {InvitationPrefix: "bad-prefix"}} {
		if validInvitationKeys([]App{a, other}) {
			t.Fatal("accepted invalid configuration")
		}
	}
}
func TestInvitationCodeFormats(t *testing.T) {
	for _, app := range []App{{}, {InvitationPrefix: "AHA"}} {
		code := app.NewInvitationCode()
		hash, err := app.InvitationHash(code)
		if err != nil || len(hash) != 64 {
			t.Fatal("invalid generated code")
		}
		other, err := app.InvitationHash(strings.ToLower(strings.TrimPrefix(code, "AHA-")))
		if err != nil || hash != other {
			t.Fatal("normalization failed")
		}
		if _, err := app.InvitationHash("AHA-OOOOO"); err == nil {
			t.Fatal("accepted ambiguous symbols")
		}
	}
}
