package main

import (
	"net"
	"net/http"
)

// startHTTPServer reuses the supervisor's listener or binds before starting
// background work that may call this server.
func startHTTPServer(server *http.Server, listener net.Listener, onListening func(net.Addr)) (<-chan error, error) {
	if listener == nil {
		addr := server.Addr
		if addr == "" {
			addr = ":http"
		}
		var err error
		listener, err = net.Listen("tcp", addr)
		if err != nil {
			return nil, err
		}
	}
	serverErrors := make(chan error, 1)
	go func() {
		serverErrors <- server.Serve(listener)
		close(serverErrors)
	}()
	if onListening != nil {
		onListening(listener.Addr())
	}
	return serverErrors, nil
}
