// v03-lb 是 hub 入口的替身：四层直通（不终结 TLS）、轮询各网关副本；连不上的副本跳过。
package main

import (
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	listen   = flag.String("listen", "127.0.0.1:20300", "entry address")
	backends = flag.String("backends", "", "comma separated backends")
	admin    = flag.String("admin", "127.0.0.1:20397", "admin listener")
)

type lb struct {
	mu    sync.Mutex
	bs    []string
	next  atomic.Uint64
	conns atomic.Int64
	fails atomic.Int64
}

func (l *lb) list() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.bs...)
}

func (l *lb) handle(c net.Conn) {
	defer c.Close()
	bs := l.list()
	if len(bs) == 0 {
		return
	}
	start := int(l.next.Add(1))
	var up net.Conn
	var err error
	for k := 0; k < len(bs); k++ {
		up, err = net.DialTimeout("tcp", bs[(start+k)%len(bs)], 2*time.Second)
		if err == nil {
			break
		}
		l.fails.Add(1)
	}
	if up == nil {
		return
	}
	defer up.Close()
	l.conns.Add(1)
	defer l.conns.Add(-1)
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, c); closeWrite(up); done <- struct{}{} }()
	go func() { _, _ = io.Copy(c, up); closeWrite(c); done <- struct{}{} }()
	<-done
	<-done
}

func closeWrite(c net.Conn) {
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.CloseWrite()
	}
}

func main() {
	flag.Parse()
	l := &lb{bs: strings.Split(*backends, ",")}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	http.HandleFunc("/backends", func(w http.ResponseWriter, r *http.Request) {
		if s := r.URL.Query().Get("set"); s != "" {
			l.mu.Lock()
			l.bs = strings.Split(s, ",")
			l.mu.Unlock()
		}
		fmt.Fprintf(w, "%v conns=%d dialFails=%d\n", l.list(), l.conns.Load(), l.fails.Load())
	})
	go func() { log.Fatal(http.ListenAndServe(*admin, nil)) }()
	for {
		c, err := ln.Accept()
		if err != nil {
			log.Fatal(err)
		}
		go l.handle(c)
	}
}
