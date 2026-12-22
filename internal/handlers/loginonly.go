package handlers

import (
	"github.com/eqoa/server/internal/database"
	"github.com/eqoa/server/internal/protocol"
)

// RegisterLoginHandlers is the login service's share of RegisterDefaultHandlers
// (cmd/gameserver -role login): the login connection's version check and sign-in,
// answered with the server list. It serves no game, so there is no character
// handler, and a game sign-in (0x0001) sent here is not handled.
func RegisterLoginHandlers(r *Registry, accountStore *database.SQLiteAccountStore, serverIP string) *ServerHandler {
	serverHandler := NewServerHandler(serverIP)
	authHandler := NewAuthHandlerFull(serverHandler, nil, accountStore)
	r.mu.Lock()
	r.authHandler = authHandler
	r.mu.Unlock()
	r.Register(protocol.OpcodeDiscVersion, authHandler.HandleDiscVersion)
	r.Register(protocol.OpcodeAuthenticate, authHandler.HandleAuthenticate)
	return serverHandler
}
