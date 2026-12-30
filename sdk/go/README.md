# Beacon Go SDK

Import `github.com/luminyra/beacon/sdk/go` as `beacon`. The SDK is an
independent Go module and uses only the Go standard library (Go 1.27+). Stable
releases use the directory-prefixed tag `sdk/go/vX.Y.Z`.

Install a released version with:

```sh
go get github.com/luminyra/beacon/sdk/go@v0.1.0
```

For a local checkout, point the consuming module at the SDK directory:

```sh
go mod edit -replace github.com/luminyra/beacon/sdk/go=/absolute/path/to/beacon/sdk/go
go get github.com/luminyra/beacon/sdk/go
```

```go
import (
    "context"
    "github.com/luminyra/beacon/sdk/go"
)

func links(ctx context.Context, token string) ([]beacon.Link, error) {
    c, err := beacon.New(beacon.Config{
        BaseURL: "https://beacon.example.org", App: "shop", Env: "prod", Token: token,
    })
    if err != nil { return nil, err }
    var links []beacon.Link
    filter := beacon.CatalogFilter{Active: true, Limit: 50}
    for {
        page, err := c.Links(ctx, filter)
        if err != nil { return nil, err }
        links = append(links, page.Items...)
        if page.NextCursor == "" { return links, nil }
        filter.Cursor = page.NextCursor
    }
}
```

## Credentials and methods

| Caller | Methods | Contract |
| --- | --- | --- |
| Anonymous | `Resolve`, `Visit`, `Track` | HEAD resolves a short code. GET can create a touch in the destination's `bc` parameter. Neither follows the redirect. Forward a visitor's DNT or GPC preference with `OptedOut`. |
| Ward user | `Share`, `Bind`, `Forget` | Pass the user's current access token in `Token`. Bind a touch after login. Forget removes the caller's Beacon data within the server's deletion policy. |
| Trusted backend | `Convert` | Configure `App` and `ConversionKey`. Supply the event's original occurrence time and reuse the same ID for one business fact. Success does not guarantee attribution. |
| Ward operator | `Operator`, `Enrollment`, `Enroll` | Discover accessible apps without an app selection. Select an app for enrollment. Provisioning requires the appropriate role. |
| Ward operator | `State`, `Summary`, `Funnel` | Select `App` and `Env` for a snapshot, totals or an ordered report. |
| Ward operator | `Channels`, `Placements`, `Campaigns`, `Links` and `SaveChannel`, `SavePlacement`, `SaveCampaign`, `SaveLink` | Use the same filters for every page. Save the complete object with an empty ID to create it or the returned ID to update it. |
| Ward operator | `IssueInvitations`, `Invitations`, `Redemptions`, `RevokeInvitation` | Capture codes securely on issuance. Lists return hints and support batch and cursor filters. |
| Private invitation service | [invitations](invitations/README.md) | Separate service and admission credentials for app-scoped registration flows. |

Clients are safe to reuse within one caller's scope. Use HTTPS or loopback
HTTP. The client copies an optional `HTTPClient`, disables redirects and
defaults to a five-second timeout when no timeout is set. Set context deadlines.
There are no application-level retries. In particular, reconcile lost creation
and issuance responses before submitting another request.

Use `errors.Is` for `ErrInvalid`, `ErrMissingCredential`, `ErrUnauthorized`,
`ErrForbidden`, `ErrNotFound`, `ErrConflict`, `ErrLimited`, `ErrUnavailable`
and `ErrResponse`. Use `errors.As` for `*beacon.HTTPError` and its status code.
Keep tokens, keys, touches and invitation codes out of logs.
