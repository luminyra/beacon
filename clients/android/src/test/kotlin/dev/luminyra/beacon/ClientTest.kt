package dev.luminyra.beacon

import kotlin.test.*
import kotlinx.coroutines.runBlocking
import okhttp3.*
import okhttp3.ResponseBody.Companion.toResponseBody

class ClientTest {
    private val base = "https://api.test/gateway"
    private fun mock(handler: (Request) -> Response) = OkHttpClient.Builder()
        .addInterceptor { handler(it.request()) }.build()

    private fun Request.reply(json: String = "{}", status: Int = 200) = Response.Builder()
        .request(this).protocol(Protocol.HTTP_1_1).code(status).message("test")
        .body(json.toResponseBody()).build()

    @Test fun rejectServiceCredentialsBeforeTransport() = runBlocking {
        val client = mock { error("Unexpected transport call") }
        for (token in listOf("sk_test", "ward_sk_test", "till_sk_test", "parley_sk_test", "berth_enroll_x", "my-app_enroll_x", "mk_bad", "a b")) {
            val http = ServiceHttp(base, { token }, client)
            assertFailsWith<IllegalArgumentException> { http.request<Unit>("GET", "/test") }
        }
    }

    @Test fun readErrorDetailsAndBackoff() = runBlocking {
        val client = mock {
            it.reply("""{"message":"slow","details":[{"reason":"LIMIT"}]}""", 429)
                .newBuilder().header("Retry-After", "10").build()
        }
        val http = ServiceHttp(base, { "user" }, client)
        val error = assertFailsWith<HttpError> { http.request<Unit>("GET", "/test") }
        assertEquals(429, error.status)
        assertEquals("LIMIT", error.code)
        assertEquals("10", error.retryAfter)
    }

    @Test fun publicTouchAndAuthenticatedBinding() = runBlocking {
        val requests = mutableListOf<Request>()
        val client = BeaconClient(base, { "user" }, mock { requests += it; it.reply() })
        assertEquals("$base/r/x%2Fy", client.redirectUrl("x/y"))
        client.track(BeaconEvent("touch", "view"))
        client.bind("touch")
        assertNull(requests.first().header("Authorization"))
        assertEquals("Bearer user", requests.last().header("Authorization"))
    }

    private val link = "https://app.test/open?bc=abcdefghijklmnopqrstuv"

    @Test fun consentOriginDedupAndRestoration() = runBlocking {
        val calls = mutableListOf<Request>()
        val api = BeaconClient(base, { "user" }, mock { calls += it; it.reply() })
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
        assertEquals(listOf<String?>(null, "Bearer user"), calls.map { it.header("Authorization") })
    }

    @Test fun failedForgetStillClearsLocalConsent() = runBlocking {
        val api = BeaconClient(base, { "user" }, mock { it.reply("{}", 503) })
        val tracker = BeaconAttribution(api, "one", setOf("https://app.test"))
        tracker.setConsent(true)
        assertTrue(tracker.capture(link))
        assertFailsWith<HttpError> { tracker.forget() }
        assertNull(tracker.snapshot())
        assertFalse(tracker.capture(link))
    }
}
