// lab agent: "serve P1,P2" opens TCP listeners; "probe" executes batches of TCP connect probes read from stdin.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

type P struct {
	ID   int    `json:"i"`
	Addr string `json:"a"`
}

func main() {
	if len(os.Args) < 2 {
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		for _, p := range strings.Split(os.Args[2], ",") {
			l, err := net.Listen("tcp", ":"+p)
			if err != nil {
				fmt.Println(err)
				os.Exit(1)
			}
			go func() {
				for {
					c, err := l.Accept()
					if err == nil {
						c.Write([]byte("ok"))
						c.Close()
					}
				}
			}()
		}
		select {}
	case "probe": // one JSON batch {"t":ms,"p":[{i,a}]} per line -> one JSON map per line
		sc := bufio.NewScanner(os.Stdin)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		for sc.Scan() {
			var b struct {
				T int `json:"t"`
				P []P `json:"p"`
			}
			if json.Unmarshal(sc.Bytes(), &b) != nil {
				continue
			}
			out := make(map[int]int, len(b.P))
			var mu sync.Mutex
			var wg sync.WaitGroup
			sem := make(chan struct{}, 192)
			for _, p := range b.P {
				wg.Add(1)
				go func(p P) {
					defer wg.Done()
					sem <- struct{}{}
					defer func() { <-sem }()
					c, err := net.DialTimeout("tcp", p.Addr, time.Duration(b.T)*time.Millisecond)
					ok := 0
					if err == nil {
						c.Close()
						ok = 1
					}
					mu.Lock()
					out[p.ID] = ok
					mu.Unlock()
				}(p)
			}
			wg.Wait()
			s, _ := json.Marshal(out)
			fmt.Println(string(s))
		}
	}
}
