package routeros

import (
	"regexp"
	"strconv"
	"strings"
)

var loginSuccessPattern = regexp.MustCompile(`^user ([A-Za-z0-9._-]{1,64}) logged in(?: from (\S+))? via ([A-Za-z0-9][A-Za-z0-9._()-]{0,39})$`)
var loginFailurePattern = regexp.MustCompile(`^login failure for user ([A-Za-z0-9._-]{1,64})(?: from (\S+))? via ([A-Za-z0-9][A-Za-z0-9._()-]{0,39})$`)
var loginTimePattern = regexp.MustCompile(`^[0-9A-Za-z:./ -]{1,40}$`)
var packageNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,40}$`)

// ParseReading reads the tab-separated snapshot produced by ReadScript.
func ParseReading(output string) Reading {
	reading := Reading{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Split(line, "\t")
		switch fields[0] {
		case "identity":
			if len(fields) >= 3 {
				reading.IdentityName = fields[1]
				reading.IdentityVersion = fields[2]
			}
		case "route":
			if len(fields) >= 5 {
				distance, _ := strconv.Atoi(fields[3])
				comment := ""
				if len(fields) >= 6 {
					comment = fields[5]
				}
				reading.Routes = append(reading.Routes, Route{
					Gateway:       fields[1],
					Active:        fields[2] == "true",
					Distance:      distance,
					InterfaceName: interfaceFromImmediate(fields[4], fields[1]),
					Comment:       comment,
				})
			}
		case "forward":
			if len(fields) >= 5 {
				reading.Forward = append(reading.Forward, ForwardRule{
					Action:       fields[1],
					Comment:      fields[2],
					InInterface:  fields[3],
					OutInterface: fields[4],
				})
			}
		case "address":
			if len(fields) >= 3 {
				reading.Addresses = append(reading.Addresses, Address{
					InterfaceName: fields[1],
					Value:         fields[2],
				})
			}
		case "lte":
			if len(fields) >= 3 {
				reading.LTE = append(reading.LTE, LTE{
					Name:    fields[1],
					Running: fields[2] == "true",
				})
			}
		case "lease":
			if len(fields) >= 3 {
				hostName := ""
				if len(fields) >= 4 {
					hostName = fields[3]
				}
				reading.Leases = append(reading.Leases, Lease{
					Address:  fields[1],
					MAC:      fields[2],
					HostName: hostName,
				})
			}
		case "arp":
			if len(fields) >= 4 {
				reading.ARP = append(reading.ARP, ARPEntry{
					Address:       fields[1],
					MAC:           fields[2],
					InterfaceName: fields[3],
				})
			}
		case "neighbor":
			if len(fields) >= 5 {
				reading.Neighbors = append(reading.Neighbors, Neighbor{
					Address:       fields[1],
					MAC:           fields[2],
					Identity:      fields[3],
					InterfaceName: fields[4],
				})
			}
		case "bridge":
			if len(fields) >= 3 {
				reading.BridgePorts = append(reading.BridgePorts, BridgePort{
					InterfaceName: fields[1],
					Bridge:        fields[2],
				})
			}
		case "dhcp":
			if len(fields) >= 3 {
				distance, _ := strconv.Atoi(fields[2])
				comment := ""
				if len(fields) >= 4 {
					comment = fields[3]
				}
				reading.DHCPClients = append(reading.DHCPClients, DHCPClient{
					InterfaceName: fields[1],
					Distance:      distance,
					Comment:       comment,
				})
			}
		case "nat":
			if len(fields) >= 5 {
				reading.NAT = append(reading.NAT, NATRule{
					Chain:         fields[1],
					Action:        fields[2],
					InterfaceName: fields[3],
					Comment:       fields[4],
				})
			}
		case "login":
			if login, ok := parseLogin(fields, false); ok {
				reading.Logins = append(reading.Logins, login)
			}
		case "failure":
			if login, ok := parseLogin(fields, true); ok {
				reading.Logins = append(reading.Logins, login)
			}
		case "session":
			if len(fields) >= 4 && fields[1] != "" && fields[2] != "" && fields[3] != "" {
				reading.Sessions = append(reading.Sessions, Session{User: fields[1], Address: fields[2], Via: fields[3]})
			}
		case "package":
			if len(fields) >= 3 && packageNamePattern.MatchString(fields[1]) && packageNamePattern.MatchString(fields[2]) {
				reading.Packages = append(reading.Packages, Package{Name: fields[1], Version: fields[2]})
			}
		case "update":
			if len(fields) >= 3 {
				reading.UpdateInstalled = fields[1]
				reading.UpdateLatest = fields[2]
			}
		case "check":
			if len(fields) >= 2 {
				received, err := strconv.Atoi(fields[1])
				if err == nil {
					reading.CheckReceived = &received
				}
			}
		}
	}
	return reading
}

func parseLogin(fields []string, failed bool) (Login, bool) {
	if len(fields) < 3 || !loginTimePattern.MatchString(fields[1]) {
		return Login{}, false
	}
	message := strings.Join(fields[2:], "\t")
	pattern := loginSuccessPattern
	if failed {
		pattern = loginFailurePattern
	}
	match := pattern.FindStringSubmatch(message)
	if match == nil {
		return Login{}, false
	}
	return Login{Time: fields[1], User: match[1], Via: match[3], Source: match[2], Failed: failed}, true
}

func interfaceFromImmediate(immediate string, gateway string) string {
	if strings.Contains(immediate, "%") {
		parts := strings.SplitN(immediate, "%", 2)
		if len(parts) == 2 {
			return parts[1]
		}
	}
	if gateway != "" && !strings.Contains(gateway, ".") && !strings.Contains(gateway, ":") {
		return gateway
	}
	return ""
}

// ActiveRoute returns the active default with the lowest distance.
func ActiveRoute(routes []Route) *Route {
	var chosen *Route
	for index := range routes {
		route := routes[index]
		if !route.Active {
			continue
		}
		if chosen == nil || route.Distance < chosen.Distance {
			copy := route
			chosen = &copy
		}
	}
	return chosen
}
