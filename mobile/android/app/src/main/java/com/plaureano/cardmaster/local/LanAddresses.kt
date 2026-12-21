package com.plaureano.cardmaster.local

import java.net.Inet4Address
import java.net.InetAddress

internal object LanAddresses {
    fun isAllowedTransport(wifi: Boolean, ethernet: Boolean, bluetooth: Boolean, cellular: Boolean): Boolean =
        !cellular && (wifi || ethernet || bluetooth)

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
}
