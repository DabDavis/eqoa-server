package session

import "net"

// admit is asked before a session is made for addr; false makes none. This
// one always says yes: a build may set its own in an init.
var admit = func(m *Manager, addr *net.UDPAddr) bool { return true }
