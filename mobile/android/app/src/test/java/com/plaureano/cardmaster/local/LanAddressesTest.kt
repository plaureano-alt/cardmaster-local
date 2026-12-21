package com.plaureano.cardmaster.local

import java.net.InetAddress
import java.net.SocketException
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class LanAddressesTest {
    private fun allowedWifi(trusted: Boolean = true, notRestricted: Boolean = true, notVpn: Boolean = true): Boolean =
        LanAddresses.isAllowedCapabilities(
            wifi = true, ethernet = false, bluetooth = false, cellular = false, vpn = false,
            trusted = trusted, notRestricted = notRestricted, notVpn = notVpn
        )

    @Test fun filtersDeduplicatesAndSortsIPv4() {
        val addresses = listOf("10.0.2.15", "127.0.0.1", "169.254.1.2", "::1",
            "0.0.0.0", "192.168.1.42", "10.0.2.15").map(InetAddress::getByName)
        assertEquals(listOf("10.0.2.15", "192.168.1.42"), LanAddresses.filterIpv4Addresses(addresses))
    }

    @Test fun hotspotFallbackMergesFiltersAndSurvivesLookupFailures() {
        val visited = mutableListOf<String>()
        val merged = LanAddresses.mergeWithFallback(
            listOf("192.168.1.42", "10.0.2.15"),
            setOf("10.0.0.4")
        ) { name ->
            visited.add(name)
            when (name) {
                "ap0" -> listOf("192.168.43.1", "10.0.2.15", "127.0.0.1", "169.254.1.2", "::1", "10.0.0.4").map(InetAddress::getByName)
                "swlan0" -> throw SocketException("unavailable")
                "softap0" -> throw SecurityException("denied")
                else -> emptyList()
            }
        }
        assertEquals("10.0.2.15,192.168.1.42,192.168.43.1", merged)
        assertEquals(listOf("ap0", "swlan0", "softap0", "wlan0", "wlan1", "bt-pan", "rndis0"), visited)
    }

    @Test fun csvParsingAndFormattingDiscardInvalidAndDuplicateAddresses() {
        val input = " 192.168.1.42,10.0.2.15,10.0.2.15,::1,169.254.0.2,127.0.0.1,example.com,999.1.1.1 "
        assertEquals(listOf("10.0.2.15", "192.168.1.42"), LanAddresses.parseCsv(input))
        assertEquals("10.0.2.15,192.168.1.42", LanAddresses.formatCsv(LanAddresses.parseCsv(input)))
        assertEquals("", LanAddresses.formatCsv(emptyList()))
    }

    @Test fun cellularIsNeverAllowedEvenWithAnotherTransport() {
        assertTrue(LanAddresses.isAllowedTransport(wifi = true, ethernet = false, bluetooth = false, cellular = false, vpn = false))
        assertTrue(LanAddresses.isAllowedTransport(wifi = false, ethernet = true, bluetooth = false, cellular = false, vpn = false))
        assertTrue(LanAddresses.isAllowedTransport(wifi = false, ethernet = false, bluetooth = true, cellular = false, vpn = false))
        assertFalse(LanAddresses.isAllowedTransport(wifi = true, ethernet = false, bluetooth = false, cellular = true, vpn = false))
        assertFalse(LanAddresses.isAllowedTransport(wifi = false, ethernet = false, bluetooth = false, cellular = false, vpn = false))
    }

    @Test fun vpnIsRejectedEvenWhenWifiOrEthernetIsAlsoReported() {
        assertFalse(LanAddresses.isAllowedTransport(wifi = true, ethernet = false, bluetooth = false, cellular = false, vpn = true))
        assertFalse(LanAddresses.isAllowedTransport(wifi = false, ethernet = true, bluetooth = false, cellular = false, vpn = true))
    }

    @Test fun completeCapabilityCheckStillRejectsCellularAndVpnTransports() {
        assertFalse(LanAddresses.isAllowedCapabilities(true, false, false, true, false, true, true, true))
        assertFalse(LanAddresses.isAllowedCapabilities(true, false, false, false, true, true, true, true))
        assertFalse(LanAddresses.isAllowedCapabilities(false, false, false, false, false, true, true, true))
        assertTrue(LanAddresses.isAllowedCapabilities(false, true, false, false, false, true, true, true))
        assertTrue(LanAddresses.isAllowedCapabilities(false, false, true, false, false, true, true, true))
    }

    @Test fun vpnCapabilityChangeRemovesAndRestoresNetworkAddresses() {
        val tracker = LanNetworkTracker()
        tracker.finishSeed()
        tracker.onLinkPropertiesChanged(7L, listOf("192.168.1.7"))
        tracker.onCapabilitiesChanged(7L, LanAddresses.isAllowedTransport(true, false, false, false, false))
        assertEquals("192.168.1.7", tracker.csv())
        tracker.onCapabilitiesChanged(7L, LanAddresses.isAllowedTransport(true, false, false, false, true))
        assertEquals("", tracker.csv())
        tracker.onCapabilitiesChanged(7L, LanAddresses.isAllowedTransport(true, false, false, false, false))
        assertEquals("192.168.1.7", tracker.csv())
    }

    @Test fun initialSeedRejectsUntrustedRestrictedAndVpnNetworks() {
        val tracker = LanNetworkTracker()
        tracker.seed(1L, allowedWifi(trusted = false), listOf("192.168.1.1"))
        tracker.seed(2L, allowedWifi(notRestricted = false), listOf("192.168.1.2"))
        tracker.seed(3L, allowedWifi(notVpn = false), listOf("192.168.1.3"))
        tracker.seed(4L, allowedWifi(), listOf("192.168.1.4"))
        tracker.finishSeed()
        assertEquals("192.168.1.4", tracker.csv())
    }

    @Test fun capabilityChangesRemoveUntrustedRestrictedAndVpnNetworks() {
        val tracker = LanNetworkTracker()
        tracker.finishSeed()
        tracker.onLinkPropertiesChanged(1L, listOf("192.168.1.7"))
        tracker.onCapabilitiesChanged(1L, allowedWifi())
        assertEquals("192.168.1.7", tracker.csv())
        for (disallowed in listOf(
            allowedWifi(trusted = false), allowedWifi(notRestricted = false), allowedWifi(notVpn = false)
        )) {
            tracker.onCapabilitiesChanged(1L, disallowed)
            assertEquals("", tracker.csv())
            tracker.onCapabilitiesChanged(1L, allowedWifi())
            assertEquals("192.168.1.7", tracker.csv())
        }
    }

    @Test fun callbacksCombineNetworksAndRespectLossAndCapabilityChanges() {
        val tracker = LanNetworkTracker()
        tracker.finishSeed()
        tracker.onLinkPropertiesChanged(1L, listOf("192.168.1.42", "127.0.0.1"))
        assertEquals("", tracker.csv())
        tracker.onCapabilitiesChanged(1L, true)
        assertEquals("192.168.1.42", tracker.csv())
        tracker.onCapabilitiesChanged(2L, true)
        tracker.onLinkPropertiesChanged(2L, listOf("10.0.2.15", "192.168.1.42"))
        assertEquals("10.0.2.15,192.168.1.42", tracker.csv())
        tracker.onCapabilitiesChanged(1L, false)
        tracker.onLinkPropertiesChanged(2L, listOf("10.0.2.16"))
        assertEquals("10.0.2.16", tracker.csv())
        tracker.onCapabilitiesChanged(1L, true)
        tracker.onLost(2L)
        assertEquals("192.168.1.42", tracker.csv())
        tracker.onLost(1L)
        assertEquals("", tracker.csv())
        tracker.onCapabilitiesChanged(1L, true)
        tracker.onLinkPropertiesChanged(1L, listOf("192.168.1.50"))
        assertEquals("192.168.1.50", tracker.csv())
    }

    @Test fun seedNeverOverwritesCallbackFieldsOrResurrectsLostNetworks() {
        val tracker = LanNetworkTracker()
        tracker.onCapabilitiesChanged(1L, false)
        tracker.onLinkPropertiesChanged(2L, listOf("10.0.2.99"))
        tracker.onLost(3L)
        tracker.seed(1L, true, listOf("192.168.1.1"))
        tracker.seed(2L, true, listOf("10.0.2.1"))
        tracker.seed(3L, true, listOf("192.168.1.3"))
        tracker.seed(4L, true, listOf("192.168.1.4"))
        tracker.onLost(5L)
        tracker.onCapabilitiesChanged(5L, true)
        tracker.onLinkPropertiesChanged(5L, listOf("192.168.1.5"))
        tracker.seed(5L, false, listOf("192.168.1.55"))
        assertEquals("10.0.2.99,192.168.1.4,192.168.1.5", tracker.csv())
        tracker.finishSeed()
        tracker.seed(4L, true, listOf("192.168.1.99"))
        tracker.onCapabilitiesChanged(1L, true)
        assertEquals("10.0.2.99,192.168.1.1,192.168.1.4,192.168.1.5", tracker.csv())
        tracker.onLost(4L)
        assertEquals("10.0.2.99,192.168.1.1,192.168.1.5", tracker.csv())
    }
}
