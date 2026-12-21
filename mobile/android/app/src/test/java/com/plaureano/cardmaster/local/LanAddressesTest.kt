package com.plaureano.cardmaster.local

import java.net.InetAddress
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class LanAddressesTest {
    @Test fun filtersDeduplicatesAndSortsIPv4() {
        val addresses = listOf("10.0.2.15", "127.0.0.1", "169.254.1.2", "::1",
            "0.0.0.0", "192.168.1.42", "10.0.2.15").map(InetAddress::getByName)
        assertEquals(listOf("10.0.2.15", "192.168.1.42"), LanAddresses.filterIpv4Addresses(addresses))
    }

    @Test fun csvParsingAndFormattingDiscardInvalidAndDuplicateAddresses() {
        val input = " 192.168.1.42,10.0.2.15,10.0.2.15,::1,169.254.0.2,127.0.0.1,example.com,999.1.1.1 "
        assertEquals(listOf("10.0.2.15", "192.168.1.42"), LanAddresses.parseCsv(input))
        assertEquals("10.0.2.15,192.168.1.42", LanAddresses.formatCsv(LanAddresses.parseCsv(input)))
        assertEquals("", LanAddresses.formatCsv(emptyList()))
    }

    @Test fun cellularIsNeverAllowedEvenWithAnotherTransport() {
        assertTrue(LanAddresses.isAllowedTransport(wifi = true, ethernet = false, bluetooth = false, cellular = false))
        assertTrue(LanAddresses.isAllowedTransport(wifi = false, ethernet = true, bluetooth = false, cellular = false))
        assertTrue(LanAddresses.isAllowedTransport(wifi = false, ethernet = false, bluetooth = true, cellular = false))
        assertFalse(LanAddresses.isAllowedTransport(wifi = true, ethernet = false, bluetooth = false, cellular = true))
        assertFalse(LanAddresses.isAllowedTransport(wifi = false, ethernet = false, bluetooth = false, cellular = false))
    }
}
