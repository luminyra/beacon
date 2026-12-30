# @luminyra/beacon

Referral redirects, attribution events, sharing, binding and forgetting.
Browser ES modules with TypeScript declarations and no runtime dependencies.

## Install from source

With Node 22 or later, run `npm ci`, `npm test` and `npm pack` in
`sdk/typescript`. In your application install the resulting archive.

```sh
npm install /path/to/luminyra-beacon-0.1.0.tgz
```

## Usage

```ts
import { BeaconClient } from '@luminyra/beacon'

const beacon = new BeaconClient({ baseUrl: '/', accessToken })
const link = beacon.redirectUrl(code)
const touch = new URL(location.href).searchParams.get('bc')
if (consent && touch) await beacon.track({ touch, event: 'open', platform: 'web' })
```

Paths already contain `/r` and `/beacon/v1`. Navigate to the redirect URL
as a link. Tracking is public. Check consent again before calling
`beacon.bind(touch)` after sign-in. Sharing, binding and forgetting need a user token.

Use the service's HTTPS base URL including any gateway prefix. The sample
paths assume a same-origin gateway. HTTP is allowed only on localhost.
Supply the user's short-lived `accessToken` as a string or a callback
returning the latest token, optionally async. Never ship machine credentials.
You can inject `fetch` for testing.

HTTP failures throw `HttpError` with `status`, `code`, `message`, `details`
and `retryAfter`. Pass an optional `AbortSignal` last to cancel a request.
Fetch and abort errors propagate directly. Writes are never retried automatically.
A request takes at most 30 seconds, plus the wait of a long poll. Set `timeoutMs` for
another limit, or 0 for none but your signal.

## Consent-aware attribution

```ts
import { BeaconAttribution } from '@luminyra/beacon'

const attribution = new BeaconAttribution(beacon)
attribution.setConsent(hasConsent)
attribution.capture(location.href)
await attribution.track('open')
// After sign-in and a fresh consent check:
await attribution.bind()
```

Tracking starts disabled. Only a single valid `bc` value replaces the last touch.
By default the cache lives in memory for one day. For cross-page use pass
`{ cache: { storage: sessionStorage, key: scopedKey }, ttlMs }` with a key
unique to the app, environment and profile. Never exceed 30 days. Server
attribution windows still apply. Storage errors propagate to the application.
`false` from track/bind means the request was skipped. Call `setConsent(false)`
on withdrawal or logout to abort pending tracking and clear local attribution.
Call `await attribution.forget()` for explicit server-side erasure while
signed in. This wrapper cannot undo existing redirects or gate direct client calls.

## Contract

[sdk/contract/openapi.json](../../sdk/contract/openapi.json) describes the user API, and a Go test compares it
with the handlers. `npm run generate` writes the methods and types and the HTTP code of all three
clients from it. Names that differ between the languages are in [sdk/contract/rpc.json](../../sdk/contract/rpc.json).
The [generator](tool/generate.mjs) is the same in every service. Change it in
[luminyra/.github](https://github.com/luminyra/.github/tree/main/sdk) and run `sync.sh` there.
