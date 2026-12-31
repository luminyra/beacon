package dev.luminyra.beacon

import kotlin.test.*
import kotlinx.coroutines.runBlocking

class ClientTest {
    private val base = "https://api.test/gateway"

    @Test fun rejectServiceCredentialsBeforeTransport() = runBlocking {
        val client = mock { error("Unexpected transport call") }
        for (token in listOf("sk_test", "ward_sk_test", "till_sk_test", "parley_sk_test", "berth_enroll_x", "my-app_enroll_x", "mk_bad", "a b")) {
            val http = ServiceHttp(base, { token }, client)
            assertFailsWith<IllegalArgumentException> { http.request<Unit>("GET", "/test") }
        }
    }

    @Test fun readErrorDetailsAndBackoff() = runBlocking {
        val client = mock {
            Reply("""{"message":"slow","details":[{"reason":"LIMIT"}]}""", 429, "Retry-After" to "10")
        }
        val http = ServiceHttp(base, { "user" }, client)
        val error = assertFailsWith<HttpError> { http.request<Unit>("GET", "/test") }
        assertEquals(429, error.status)
        assertEquals("LIMIT", error.code)
        assertEquals("10", error.retryAfter)
    }

    @Test fun publicTouchAndAuthenticatedBinding() = runBlocking {
        val requests = mutableListOf<Sent>()
        val client = BeaconClient(base, { "user" }, mock { requests += it; Reply() })
        assertEquals("$base/r/x%2Fy", client.redirectUrl("x/y"))
        client.track(BeaconEvent("touch", "view"))
        client.bind("touch")
        assertNull(requests.first().headers["Authorization"])
        assertEquals("Bearer user", requests.last().headers["Authorization"])
    }

    private val link = "https://app.test/open?bc=abcdefghijklmnopqrstuv"

    @Test fun consentOriginDedupAndRestoration() = runBlocking {
        val calls = mutableListOf<Sent>()
        val api = BeaconClient(base, { "user" }, mock { calls += it; Reply() })
        var now = 1L
        fun session(scope: String) = BeaconAttribution(api, scope, setOf("https://app.test")) { now }
        val visitor = session("one")
        assertFalse(visitor.capture(link))
        assertFalse(visitor.track("visit"))
        visitor.setConsent(true)
        assertFalse(visitor.capture(link.replace("app.test", "app.test.evil")))
        assertFalse(visitor.capture(link + "&bc=other"))
        assertTrue(visitor.capture(link))
        assertTrue(visitor.track("visit"))
        assertFalse(visitor.capture(link))
        assertFalse(visitor.track("visit"))
        assertTrue(visitor.bind())
        assertFalse(visitor.bind())
        val saved = assertNotNull(visitor.snapshot())
        val restored = session("one")
        assertFalse(restored.restore(saved))
        restored.setConsent(true)
        assertFalse(restored.restore(saved.copy(scope = "two")))
        assertTrue(restored.restore(saved))
        assertFalse(restored.track("visit"))
        now += 30L * 86400000
        assertNull(restored.snapshot())
        assertFalse(restored.restore(saved))
        assertEquals(listOf<String?>(null, "Bearer user"), calls.map { it.headers["Authorization"] })
    }

    @Test fun failedForgetStillClearsLocalConsent() = runBlocking {
        val api = BeaconClient(base, { "user" }, mock { Reply("{}", 503) })
        val tracker = BeaconAttribution(api, "one", setOf("https://app.test"))
        tracker.setConsent(true)
        assertTrue(tracker.capture(link))
        assertFailsWith<HttpError> { tracker.forget() }
        assertNull(tracker.snapshot())
        assertFalse(tracker.capture(link))
    }

    @Test fun readsLinksAsSharedByOthers() = runBlocking {
        val bodies = mutableListOf<String>()
        val api = BeaconClient(base, { "user" }, mock { bodies += it.body; Reply() })
        suspend fun captured(url: String, origin: String = "https://app.test"): Boolean {
            val tracker = BeaconAttribution(api, "one", setOf(origin))
            tracker.setConsent(true)
            return tracker.capture(url)
        }
        val code = "bc=abcdefghijklmnopqrstuv"
        assertTrue(captured("https://APP.test:443?utm=50%off&$code&note=a b#top"))
        assertTrue(captured("https://app.test/?%62c=abcdefghijklmnopqrstu%76"))
        assertFalse(captured("https://app.test/?$code&%62c=other"))
        assertFalse(captured("https://app.test/#?$code"))
        assertFalse(captured("http://app.test/?$code"))
        assertFalse(captured("https://user@app.test/?$code"))
        assertFalse(captured("https://app.test:8443/?$code"))
        assertTrue(captured("https://app.test:8443/?$code", "https://app.test:8443/"))
        for (origin in listOf("http://app.test", "https://app.test/a", "https://app.test?", "https://u@app.test", "app.test")) {
            assertFailsWith<IllegalArgumentException> { captured("https://app.test/?$code", origin) }
        }
        val tracker = BeaconAttribution(api, "one", setOf("https://app.test"))
        tracker.setConsent(true)
        tracker.capture("https://app.test/?$code")
        tracker.track("visit")
        assertTrue(platformName in bodies.last())
    }
}
