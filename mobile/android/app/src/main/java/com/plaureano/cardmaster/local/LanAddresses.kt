package com.plaureano.cardmaster.local

import java.net.Inet4Address
import java.net.InetAddress
import java.net.SocketException

internal object LanAddresses {
    private val hotspotNames = listOf("ap0", "swlan0", "softap0", "wlan0", "wlan1", "bt-pan", "rndis0")

    fun isAllowedTransport(
        wifi: Boolean, ethernet: Boolean, bluetooth: Boolean, cellular: Boolean, vpn: Boolean
    ): Boolean = !cellular && !vpn && (wifi || ethernet || bluetooth)

    fun isAllowedCapabilities(
        wifi: Boolean, ethernet: Boolean, bluetooth: Boolean, cellular: Boolean, vpn: Boolean,
        trusted: Boolean, notRestricted: Boolean, notVpn: Boolean
    ): Boolean = trusted && notRestricted && notVpn && isAllowedTransport(wifi, ethernet, bluetooth, cellular, vpn)

    fun filterIpv4Addresses(addresses: Iterable<InetAddress>): List<String> =
        addresses.filterIsInstance<Inet4Address>()
            .filterNot { it.isLoopbackAddress || it.isLinkLocalAddress || it.isAnyLocalAddress }
            .map { it.hostAddress!! }.distinct().sorted()

    fun parseCsv(csv: String): List<String> {
        val addresses = csv.split(',').mapNotNull { value ->
            val parts = value.trim().split('.')
            if (parts.size != 4 || parts.any { it.isEmpty() || it.any { c -> c !in '0'..'9' } }) {
                null
            } else {
                val octets = parts.map { it.toIntOrNull() }
                if (octets.any { it == null || it !in 0..255 }) null
                else InetAddress.getByAddress(octets.map { it!!.toByte() }.toByteArray())
            }
        }
        return filterIpv4Addresses(addresses)
    }

    fun formatCsv(addresses: Iterable<String>): String = parseCsv(addresses.joinToString(",")).joinToString(",")

    fun mergeWithFallback(
        discovered: List<String>,
        blocked: Set<String>,
        lookup: (String) -> Iterable<InetAddress>
    ): String {
        val fallback = hotspotNames.flatMap { name ->
            try {
                filterIpv4Addresses(lookup(name))
            } catch (_: SocketException) {
                emptyList()
            } catch (_: SecurityException) {
                emptyList()
            }
        }.filterNot { it in blocked }
        return formatCsv(discovered + fallback)
    }
}

/** Tracks callback data independently from the potentially stale initial network snapshot. */
internal class LanNetworkTracker {
    private data class State(
        var allowed: Boolean = false,
        var addresses: List<String> = emptyList(),
        var capabilitiesUpdated: Boolean = false,
        var addressesUpdated: Boolean = false
    )

    private val networks = mutableMapOf<Long, State>()
    private val lostDuringSeed = mutableSetOf<Long>()
    private var seeding = true

    @Synchronized fun onCapabilitiesChanged(id: Long, allowed: Boolean) {
        val state = networks.getOrPut(id) { State() }
        state.allowed = allowed
        state.capabilitiesUpdated = true
    }

    @Synchronized fun onLinkPropertiesChanged(id: Long, addresses: List<String>) {
        val state = networks.getOrPut(id) { State() }
        state.addresses = addresses.toList()
        state.addressesUpdated = true
    }

    @Synchronized fun onLost(id: Long) {
        networks.remove(id)
        if (seeding) lostDuringSeed.add(id)
    }

    @Synchronized fun seed(id: Long, allowed: Boolean, addresses: List<String>) {
        if (!seeding || id in lostDuringSeed) return
        val state = networks.getOrPut(id) { State() }
        if (!state.capabilitiesUpdated) state.allowed = allowed
        if (!state.addressesUpdated) state.addresses = addresses.toList()
    }

    @Synchronized fun finishSeed() {
        seeding = false
        lostDuringSeed.clear()
    }

    @Synchronized fun csv(): String =
        LanAddresses.formatCsv(networks.values.filter { it.allowed }.flatMap { it.addresses })

    @Synchronized fun blockedAddresses(): Set<String> =
        LanAddresses.parseCsv(networks.values.filterNot { it.allowed }.flatMap { it.addresses }.joinToString(",")).toSet()
}
