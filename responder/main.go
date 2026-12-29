package main

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "sim" {
		simMain(os.Args[2:])
		return
	}
	g := os.Getenv
	inst := 0
	if b, e := os.ReadFile("/state/n"); e == nil { // number of earlier process instances of this pod
		inst, _ = strconv.Atoi(string(b))
	}
	os.WriteFile("/state/n", []byte(strconv.Itoa(inst+1)), 0644)
	f, _ := os.OpenFile("/state/trace", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	c := newClient("https://" + g("KUBERNETES_SERVICE_HOST") + ":" + g("KUBERNETES_SERVICE_PORT"))
	c.crash = func() { os.Exit(137) }
	c.pause = func() { time.Sleep(16 * time.Second) }
	c.trace = func(s string) {
		l := fmt.Sprintf("%.3f i%d %s\n", float64(time.Now().UnixMilli())/1000, inst, s)
		f.WriteString(l)
		fmt.Print(l)
	}
	c.faults = parseFaults(g("FAULTS"), inst)
	r := &Run{c: c, s: g("STRATEGY"), i: Inc{g("INC"), g("NS"), g("POD"), g("UID_"), g("NODE"), g("DEP"), g("SECRET")}, sleep: time.Sleep, limit: 100}
	c.trace("START " + r.s)
	if e := r.Execute(); e != nil {
		c.trace("ERROR " + e.Error())
		os.Exit(1)
	}
	c.trace("DONE")
	time.Sleep(300 * time.Millisecond)
}
