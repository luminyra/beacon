package dev.luminyra.beacon

import kotlinx.serialization.json.*
import okhttp3.OkHttpClient

class BeaconClient(
    baseUrl: String,
    accessToken: suspend () -> String? = { null },
    httpClient: OkHttpClient = OkHttpClient(),
) {
    private val http = ServiceHttp(baseUrl, accessToken, httpClient)

    fun redirectUrl(code: String): String = http.url("/r/" + segment(code)).toString()

    suspend fun track(event: BeaconEvent): Unit =
        http.request("POST", "/beacon/v1/events", json(event), Auth.PUBLIC)

    suspend fun share(code: String): ShareLink =
        http.request("POST", "/beacon/v1/share", buildJsonObject { put("code", code) })

    suspend fun bind(touch: String): Unit =
        http.request("POST", "/beacon/v1/bind", buildJsonObject { put("touch", touch) })

    suspend fun forget(): Unit = http.request("POST", "/beacon/v1/forget")
}
