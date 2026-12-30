# Beacon for Kotlin and Android

Build referral URLs, record touches, share, bind and forget attribution.

## Local integration

This standalone Kotlin/JVM library uses JDK 17 and Kotlin 2.5.0. Add the build in `settings.gradle.kts`, adjusting the path to your checkout.

```kotlin
includeBuild("../beacon/sdk/kotlin") { name = "luminyra-beacon" }
```

In the application module's `build.gradle.kts`, use the local dependency with Maven Central enabled.

```kotlin
dependencies {
    implementation("dev.luminyra:luminyra-beacon:local")
}
```

For Android, OkHttp 5.5.1 requires compile SDK 37 or newer. We tested the following single-module setup with SDK 37.1. If your root project already selects Kotlin 2.5.0, keep that setting. Otherwise, the `apply false` declaration updates the Kotlin compiler used by Android Gradle Plugin 9.5.3 so it can read the SDK's metadata.

```kotlin
plugins {
    id("com.android.application") version "9.5.3"
    kotlin("jvm") version "2.5.0" apply false
}

android {
    compileSdk { version = release(37) { minorApiLevel = 1 } }
    defaultConfig { minSdk = 24 }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }
}
```

Android apps need `android.permission.INTERNET`. Use the HTTPS endpoint for your deployment. Cleartext is allowed only on loopback. The suspending token provider supplies the current user access token without a Bearer prefix. Never embed service keys in an app.

```kotlin
import dev.luminyra.beacon.*

suspend fun example(endpoint: String, token: suspend () -> String?, touch: String): Unit {
    val client = BeaconClient(endpoint, token)
    client.track(BeaconEvent(touch, "view"))
}
```

`redirectUrl(code)` builds the URL without following it. Open it in a browser. `track` omits credentials even when a token is available. The provider may return null for public use. `bind(touch)`, `share(code)` and `forget()` require a signed-in user.

Coroutine cancellation cancels the underlying HTTP call. Catch `HttpError` for service failures and inspect `status`, `code` and `retryAfter`. Other network failures can throw `IOException`. Avoid logging tokens, response details or request bodies. The SDK disables redirects and automatic connection retries. A request takes at most 30 seconds, plus the wait of a long poll. An `OkHttpClient` with a call timeout of its own keeps it.

## Consent and attribution

```kotlin
val tracker = BeaconAttribution(client, profileScope, setOf("https://app.example"))
tracker.setConsent(consentGranted && !privacyOptOut)
tracker.capture(landingUrl)
tracker.track("visit")
```

Use a distinct scope for each app, environment and user profile. Do not pass tokens as scopes. The default is no consent. Apply privacy settings including DNT/GPC before restoring or capturing anything. Only allowlisted HTTPS origins with a single valid `bc` are accepted. A new touch replaces the previous one. The local cache expires after 30 days from capture. Server eligibility is authoritative.

Successful sends are deduplicated by event name. Call `tracker.bind()` once after sign-in. Its result indicates that the request succeeded, never who claimed a touch. Protect any persisted `snapshot()` and call `restore(snapshot)` after consent, before accepting a new link. Clear it on sign-out or withdrawal. `setConsent(false)` clears local memory only. `forget()` also requests server erasure with the current user token and clears local consent even on network failure. Surface such errors and retry erasure explicitly. Calls are serialized and a withdrawal cannot retract an in-flight event.

## Contract

The [BeaconClient](src/main/kotlin/dev/luminyra/beacon/BeaconClient.kt) and models are generated from the [contract](../../sdk/contract/openapi.json), which a Go test compares with the handlers. After editing it, regenerate from the repository root. One [generator](../typescript/tool/generate.mjs) writes all three clients.

```sh
cd sdk/typescript
npm ci
npm run generate
```

Gradle uses the checked-in sources directly and does not require Node.js.

## Tests

From the Luminyra workspace root run `tug dev run -C beacon/sdk/kotlin -- gradle test`. Tests use a simulated transport and require no credentials.
