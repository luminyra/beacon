package dev.luminyra.beacon

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.*

@Serializable
data class BeaconEvent(
    val touch: String,
    val event: String,
    val platform: String? = null,
) {
    override fun toString(): String = "BeaconEvent([redacted])"
}

@Serializable
data class ShareLink(
    val code: String,
    val url: String,
) {
    override fun toString(): String = "ShareLink([redacted])"
}
