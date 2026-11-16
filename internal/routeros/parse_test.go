package routeros

import (
	"strings"
	"testing"
)

func TestShouldParseActiveRouteAndRejectWritesInScript(t *testing.T) {
	script, err := ReadScript("192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	if !contains(script, `/ping address="192.0.2.1"`) || !contains(script, "proplist=received") {
		t.Fatal("script missing check")
	}
	if !contains(script, `/log find where message~"logged in"`) || !contains(script, `/log find where message~"login failure"`) || !contains(script, "/user active find") || !contains(script, "/system package find") || !contains(script, "/system package update get installed-version") {
		t.Fatal("script missing login or package read")
	}
	for _, line := range splitLines(script) {
		if contains(line, "{") && !contains(line, "}") {
			t.Fatalf("command block is split across lines: %s", line)
		}
	}
	for _, word := range []string{" add ", " set ", " remove "} {
		if contains(script, word) {
			t.Fatalf("script contains %q", word)
		}
	}
	if _, err := ReadScript("192.0.2.1; /system reboot"); err == nil {
		t.Fatal("accepted an unsafe check address")
	}

	reading := ParseReading("identity\tEdge\t7.23.7\n" +
		"route\t192.0.2.1\ttrue\t1\t192.0.2.1%ether1\n" +
		"route\t10.0.0.1\tfalse\t2\t10.0.0.1%lte1\n" +
		"forward\taccept\tlan\tbridge\tether1\n" +
		"address\tlte1\t10.40.0.2/24\n" +
		"lte\tlte1\ttrue\n" +
		"lease\t192.0.2.20\tAA:BB:CC:DD:EE:FF\tphone\n" +
		"arp\t192.0.2.20\tAA:BB:CC:DD:EE:FF\tbridge\n" +
		"neighbor\t192.0.2.40\t11:22:33:44:55:66\tcamera\tbridge\n" +
		"check\t1\n")
	active := ActiveRoute(reading.Routes)
	if active == nil || active.InterfaceName != "ether1" || active.Distance != 1 {
		t.Fatalf("active %#v", active)
	}
	if len(reading.Leases) != 1 || reading.Leases[0].HostName != "phone" {
		t.Fatalf("leases %#v", reading.Leases)
	}
	if reading.CheckReceived == nil || *reading.CheckReceived != 1 {
		t.Fatal("check")
	}
	watched := ParseReading("login\t12:00:01\tuser admin logged in from 192.0.2.10 via ssh\n" +
		"failure\t12:00:02\tlogin failure for user admin from 192.0.2.10 via ssh\n" +
		"session\treader\t192.0.2.10\tssh\n" +
		"package\trouteros\t7.1\n" +
		"update\t7.1\t7.2\n")
	if len(watched.Logins) != 2 || watched.Logins[0].User != "admin" || watched.Logins[0].Via != "ssh" || watched.Logins[0].Time != "12:00:01" || watched.Logins[0].Source != "192.0.2.10" || watched.Logins[0].Failed {
		t.Fatalf("logins %#v", watched.Logins)
	}
	if !watched.Logins[1].Failed || watched.Logins[1].Source != "192.0.2.10" || watched.Logins[1].Time != "12:00:02" {
		t.Fatalf("failure %#v", watched.Logins[1])
	}
	if len(watched.Sessions) != 1 || watched.Sessions[0].User != "reader" || watched.Sessions[0].Address != "192.0.2.10" || watched.Sessions[0].Via != "ssh" {
		t.Fatalf("sessions %#v", watched.Sessions)
	}
	if len(watched.Packages) != 1 || watched.Packages[0].Name != "routeros" || watched.Packages[0].Version != "7.1" {
		t.Fatalf("packages %#v", watched.Packages)
	}
	if watched.UpdateInstalled != "7.1" || watched.UpdateLatest != "7.2" {
		t.Fatalf("update %s %s", watched.UpdateInstalled, watched.UpdateLatest)
	}
	devices := DevicesFrom(reading)
	if len(devices) != 2 || devices[1].Name != "phone" || devices[0].Name != "camera" {
		t.Fatalf("devices %#v", devices)
	}
}

func splitLines(value string) []string {
	return strings.Split(value, "\n")
}

func contains(value string, needle string) bool {
	return len(value) >= len(needle) && (value == needle || len(value) > 0 && indexOf(value, needle) >= 0)
}

func indexOf(value string, needle string) int {
	for start := 0; start+len(needle) <= len(value); start++ {
		if value[start:start+len(needle)] == needle {
			return start
		}
	}
	return -1
}
