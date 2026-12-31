package dev.luminyra.beacon

import io.ktor.http.URLProtocol
import io.ktor.http.decodeURLQueryComponent
import kotlin.time.Clock
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.Serializable

private const val WINDOW = 30L * 24 * 60 * 60 * 1000
private val codePattern = Regex("[A-Za-z0-9_-]{22}")
private val eventPattern = Regex("[a-z][a-z0-9_-]{0,63}")

@Serializable
data class AttributionSnapshot(
    val scope: String, val touch: String, val capturedAtMillis: Long,
    val sent: Set<String> = emptySet(), val bound: Boolean = false,
) {
    override fun toString() = "AttributionSnapshot([redacted])"
}

/** What events carry unless the app names a platform. */
internal expect val platformName: String

/** The values of a query parameter. Broken escapes elsewhere in a link do not matter. */
private fun query(url: String, name: String): List<String> {
    fun decode(part: String) = runCatching { part.decodeURLQueryComponent(plusIsSpace = true) }.getOrDefault(part)
    return url.substringBefore('#').substringAfter('?', "").split('&')
        .filter { decode(it.substringBefore('=')) == name }.map { decode(it.substringAfter('=', "")) }
}

/** One instance per app, environment and local user profile. No disk writes by default. */
class BeaconAttribution(
    private val client: BeaconClient,
    private val scope: String,
    landingOrigins: Set<String>,
    private val now: () -> Long = { Clock.System.now().toEpochMilliseconds() },
) {
    private val origins = landingOrigins.map {
        webUrl(it).also { url ->
            require(url.protocol == URLProtocol.HTTPS && url.encodedPath in setOf("", "/") && '?' !in it && '#' !in it) {
                "Invalid landing origin"
            }
        }
    }
    private val mutex = Mutex()
    private var allowed = false
    private var cached: AttributionSnapshot? = null

    init { require(scope.isNotBlank() && origins.isNotEmpty()) }

    suspend fun setConsent(granted: Boolean) = mutex.withLock {
        allowed = granted
        if (!granted) cached = null
    }

    private fun current(): AttributionSnapshot? {
        val value = cached ?: return null
        if (!allowed || now() - value.capturedAtMillis !in 0 until WINDOW) cached = null
        return cached
    }

    suspend fun snapshot(): AttributionSnapshot? = mutex.withLock {
        current()?.let { it.copy(sent = it.sent.toSet()) }
    }

    suspend fun restore(value: AttributionSnapshot): Boolean = mutex.withLock {
        if (!allowed || value.scope != scope || !codePattern.matches(value.touch) ||
            value.capturedAtMillis < 0 || now() - value.capturedAtMillis !in 0 until WINDOW ||
            current() != null || !value.sent.all(eventPattern::matches)) return@withLock false
        cached = value.copy(sent = value.sent.toSet())
        true
    }

    /** Accept only an unambiguous, allowlisted landing URL. Replays never extend the window. */
    suspend fun capture(url: String): Boolean = mutex.withLock {
        if (!allowed) return@withLock false
        val link = runCatching { webUrl(url.substringBefore('#').substringBefore('?')) }.getOrNull()
            ?: return@withLock false
        if (link.protocol != URLProtocol.HTTPS || origins.none { it.host == link.host && it.port == link.port }) return@withLock false
        val touch = query(url, "bc").singleOrNull() ?: return@withLock false
        if (!codePattern.matches(touch) || cached?.touch == touch) return@withLock false
        cached = AttributionSnapshot(scope, touch, now())
        true
    }

    suspend fun track(event: String, platform: String? = platformName): Boolean = mutex.withLock {
        val value = current() ?: return@withLock false
        require(eventPattern.matches(event))
        require(platform == null || platform.matches(Regex("[a-z][a-z0-9_-]{0,31}")))
        if (event in value.sent) return@withLock false
        client.track(BeaconEvent(value.touch, event, platform))
        cached = value.copy(sent = value.sent + event)
        true
    }

    /** A successful request does not reveal who owns a touch. */
    suspend fun bind(): Boolean = mutex.withLock {
        val value = current() ?: return@withLock false
        if (value.bound) return@withLock false
        client.bind(value.touch)
        cached = value.copy(bound = true)
        true
    }

    suspend fun forget() = mutex.withLock {
        allowed = false
        cached = null
        client.forget()
    }
}
