package main

// In-memory model of the API objects the playbook touches, with eager Deployment, ReplicaSet and scheduler behaviour.
// It lets the crash-point explorer run the unmodified playbook code thousands of times per second.

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

type Sim struct {
	o        map[string]M // path -> object
	rv, seq  int
	minReady int
	evBefore bool
	badIso   bool // a pod other than the suspect was quarantined or deleted by the responder
	uid      string
}

func clone(o any) any { b, _ := json.Marshal(o); var x any; json.Unmarshal(b, &x); return x }
func merge(d, p M) {
	for k, v := range p {
		if v == nil {
			delete(d, k)
		} else if m, ok := v.(M); ok {
			if _, ok := d[k].(M); !ok {
				d[k] = M{}
			}
			merge(d[k].(M), m)
		} else {
			d[k] = v
		}
	}
}

const (
	sNS  = "shop"
	sDep = "/apis/apps/v1/namespaces/shop/deployments/shop"
	sPod = "/api/v1/namespaces/shop/pods/"
	sSec = "/api/v1/namespaces/shop/secrets/cred"
	sInc = "/apis/containment.lab/v1/namespaces/shop/incidents/inc1"
)

func newSim(pre bool) *Sim {
	s := &Sim{o: map[string]M{}, minReady: 99}
	s.o[sSec] = M{"metadata": M{}, "data": M{"token": "compromised"}}
	s.o[sDep] = M{"metadata": M{"generation": 1.0}, "spec": M{"replicas": 2.0, "template": M{"metadata": M{"annotations": M{"cred": "compromised"}}}}}
	s.o[sInc] = M{"metadata": M{}, "phase": "Open"}
	for _, n := range []string{"w1", "w2"} {
		s.o["/api/v1/nodes/"+n] = M{"metadata": M{}, "spec": M{}}
	}
	s.reconcile()
	for p, o := range s.o {
		if strings.HasPrefix(p, sPod) && str(o, "spec", "nodeName") == "w1" {
			s.uid = str(o, "metadata", "uid")
		}
	}
	if pre {
		s.o["/api/v1/nodes/w1"]["spec"].(M)["unschedulable"] = true
	}
	for _, o := range s.o {
		s.bump(o)
	}
	return s
}
func (s *Sim) bump(o M) { s.rv++; o["metadata"].(M)["resourceVersion"] = fmt.Sprint(s.rv) }
func (s *Sim) owned() []string {
	var l []string
	for p, o := range s.o {
		if strings.HasPrefix(p, sPod) && str(o, "metadata", "labels", "app") == "shop" {
			l = append(l, p)
		}
	}
	sort.Strings(l)
	return l
}
func (s *Sim) reconcile() {
	d := s.o[sDep]
	n := num(dig(d, "spec", "replicas"))
	cred := str(d, "spec", "template", "metadata", "annotations", "cred")
	add := func() {
		s.seq++
		node := "w1"
		if s.seq%2 == 0 || dig(s.o["/api/v1/nodes/w1"], "spec", "unschedulable") == true {
			node = "w2"
		}
		s.o[sPod+fmt.Sprintf("shop-%03d", s.seq)] = M{"metadata": M{"uid": fmt.Sprintf("u%d", s.seq), "labels": M{"app": "shop"}, "cred": cred}, "spec": M{"nodeName": node}}
		s.bump(s.o[sPod+fmt.Sprintf("shop-%03d", s.seq)])
	}
	for _, p := range s.owned() { // rolling update, surge first
		if str(s.o[p], "metadata", "cred") != cred {
			add()
			delete(s.o, p)
		}
	}
	for len(s.owned()) < n {
		add()
	}
	for l := s.owned(); len(l) > n; l = s.owned() {
		delete(s.o, l[len(l)-1])
	}
	f := float64(n)
	d["status"] = M{"observedGeneration": dig(d, "metadata", "generation"), "updatedReplicas": f, "readyReplicas": f, "replicas": f}
}
func (s *Sim) call(m, p string, body any) (M, error) {
	b, _ := clone(body).(M)
	i := strings.LastIndex(p, "/")
	if m == "POST" {
		p += "/" + str(b, "metadata", "name")
		if s.o[p] != nil {
			return nil, apiErr{409, "exists"}
		}
		s.o[p] = b
		s.bump(b)
		if strings.Contains(p, "/evidence-") {
			s.evBefore = str(b, "data", "uid") == s.uid
		}
		return clone(b).(M), nil
	}
	_ = i
	o := s.o[p]
	if o == nil {
		return nil, apiErr{404, "not found"}
	}
	switch m {
	case "GET":
		return clone(o).(M), nil
	case "DELETE":
		if u := str(b, "preconditions", "uid"); u != "" && u != str(o, "metadata", "uid") {
			return nil, apiErr{409, "uid"}
		}
		delete(s.o, p)
	case "PATCH":
		if v := str(b, "metadata", "resourceVersion"); v != "" && v != str(o, "metadata", "resourceVersion") {
			return nil, apiErr{409, "conflict"}
		}
		if u := str(b, "metadata", "uid"); u != "" && u != str(o, "metadata", "uid") {
			return nil, apiErr{409, "uid"}
		}
		if sd, ok := b["stringData"].(M); ok {
			b["data"] = sd
			delete(b, "stringData")
		}
		if b["spec"] != nil && p == sDep {
			o["metadata"].(M)["generation"] = float64(num(dig(o, "metadata", "generation")) + 1)
		}
		merge(o, b)
		s.bump(o)
	}
	r := clone(o).(M)
	if m == "PATCH" && p == sDep || strings.HasPrefix(p, sPod) {
		s.reconcile()
	}
	if n := len(s.owned()); n < s.minReady {
		s.minReady = n
	}
	return r, nil
}

// verdict returns the violated invariants.
func (s *Sim) verdict(pre bool) []string {
	v := []string{}
	for p, o := range s.o {
		if strings.HasPrefix(p, sPod) && str(o, "metadata", "uid") == s.uid {
			v = append(v, "containment")
		}
	}
	if s.minReady < 1 {
		v = append(v, "availability")
	}
	d := s.o[sDep]
	if num(dig(d, "spec", "replicas")) != 2 {
		v = append(v, "capacity")
	}
	if (dig(s.o["/api/v1/nodes/w1"], "spec", "unschedulable") == true) != pre {
		v = append(v, "node")
	}
	for p := range s.o {
		if strings.Contains(p, "/quarantine-") {
			v = append(v, "policy")
		}
	}
	t := str(s.o[sSec], "data", "token")
	if t == "compromised" || t != str(d, "spec", "template", "metadata", "annotations", "cred") {
		v = append(v, "credential")
	}
	if !s.evBefore {
		v = append(v, "evidence")
	}
	if str(s.o[sInc], "phase") != "Closed" {
		v = append(v, "closure")
	}
	sort.Strings(v)
	return v
}

type crash struct{}

// simulate runs one scenario; returns violations, mutating calls of each instance and API writes.
func simulate(strategy, faults string, pre bool) ([]string, []int) {
	s := newSim(pre)
	var calls []int
	pod := ""
	for p, o := range s.o {
		if strings.HasPrefix(p, sPod) && str(o, "metadata", "uid") == s.uid {
			pod = strings.TrimPrefix(p, sPod)
		}
	}
	for inst := 0; inst < 7; inst++ { // Job backoffLimit = 6
		c := &Client{trace: func(string) {}, crash: func() { panic(crash{}) }, sim: s.call, faults: parseFaults(faults, inst)}
		c.pause = func() { // the second responder starts, takes over and finishes
			for k := 0; k < 7; k++ {
				c2 := &Client{trace: func(string) {}, crash: func() {}, sim: s.call}
				r2 := &Run{c: c2, s: strategy, i: Inc{"inc1", sNS, pod, s.uid, "w1", "shop", "cred"}, sleep: func(time.Duration) {}, limit: 3}
				if r2.Execute() == nil {
					break
				}
			}
		}
		r := &Run{c: c, s: strategy, i: Inc{"inc1", sNS, pod, s.uid, "w1", "shop", "cred"}, sleep: func(time.Duration) {}, limit: 3}
		ok := func() (ok bool) {
			defer func() {
				if x := recover(); x != nil {
					if _, is := x.(crash); !is {
						panic(x)
					}
					ok = false
				}
			}()
			return r.Execute() == nil
		}()
		calls = append(calls, c.n)
		if ok || strategy == "script" {
			break
		}
	}
	return s.verdict(pre), calls
}

var strategies = []string{"script", "rerun", "inspect", "donelog", "intentlog", "embedded"}
var modes = []string{"before", "after", "lost", "reject", "stale", "stalecrash"}

func simMain(a []string) {
	out := json.NewEncoder(os.Stdout)
	depth := 1
	if len(a) > 0 && a[0] != "1" { // 0: fault-free runs only, 1: single faults, 2: double crashes
		depth = int(a[0][0] - '0')
	}
	only := strategies
	if len(a) > 1 {
		only = a[1:]
	}
	for _, s := range only {
		for _, pre := range []bool{false, true} {
			v, c := simulate(s, "", pre)
			out.Encode(M{"strategy": s, "pre": pre, "faults": "", "violations": v, "calls": c})
			for n := 1; n <= c[0] && depth > 0; n++ {
				for _, m := range modes {
					f := fmt.Sprintf("%d:%s", n, m)
					v, c1 := simulate(s, f, pre)
					if depth == 1 {
						out.Encode(M{"strategy": s, "pre": pre, "faults": f, "violations": v, "calls": c1})
						continue
					}
					if m == "lost" || m == "reject" || strings.HasPrefix(m, "stale") || len(c1) < 2 {
						continue
					}
					for k := 1; k <= c1[1]; k++ {
						for _, m2 := range modes[:2] {
							f2 := fmt.Sprintf("%s;%d:%s", f, k, m2)
							v, c2 := simulate(s, f2, pre)
							out.Encode(M{"strategy": s, "pre": pre, "faults": f2, "violations": v, "calls": c2})
						}
					}
				}
			}
		}
	}
}
