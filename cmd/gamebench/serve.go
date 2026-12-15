package main

import (
	"flag"
	"fmt"
	"net/http"
	"time"
)

// serveRun serves the site for a person to play the games locally.
func serveRun(args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	site := flags.String("site", "_site", "the site gamebench site wrote")
	listen := flags.String("listen", "127.0.0.1:8080", "the address to serve on")
	if err := flags.Parse(args); err != nil {
		return err
	}
	fmt.Printf("serving %s on http://%s/\n", *site, *listen)
	server := &http.Server{Addr: *listen, Handler: http.FileServer(http.Dir(*site)), ReadHeaderTimeout: 10 * time.Second}
	return server.ListenAndServe()
}
