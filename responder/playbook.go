package main

// One containment playbook, six recovery strategies.
//   script     linear, aborts on the first error, never resumed
//   rerun      restarted from the top; create = apply; relative values re-read
//   inspect    restarted; each step skipped when the visible cluster state already satisfies it
//   donelog    restarted; completed steps and their outputs are logged after each step
//   intentlog  restarted; absolute targets are logged before each step (write-ahead)
//   embedded   restarted; every effect carries its own record in the same API write (proposed)

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

const (
	core = "/api/v1/namespaces/"
	tag  = "containment.lab/"
)

type Inc struct{ ID, NS, Pod, UID, Node, Dep, Secret string }
type Run struct {
	c     *Client
	s     string
	i     Inc
	mem   M // values remembered in process memory
	log   M // journal: step -> {phase, out}
	rv    string
	sleep func(time.Duration)
	limit int
	pend  string // intentlog: step whose completion is written with the next intent
}

var errFail = errors.New("step failed")

func (r *Run) incPath() string {
	return "/apis/containment.lab/v1/namespaces/" + r.i.NS + "/incidents/" + r.i.ID
}
func (r *Run) podPath() string { return core + r.i.NS + "/pods/" + r.i.Pod }
func (r *Run) depPath() string {
	return "/apis/apps/v1/namespaces/" + r.i.NS + "/deployments/" + r.i.Dep
}
func (r *Run) secPath() string   { return core + r.i.NS + "/secrets/" + r.i.Secret }
func (r *Run) nodePath() string  { return "/api/v1/nodes/" + r.i.Node }
func (r *Run) k(s string) string { return tag + s + "-" + r.i.ID }

// retry repeats transient failures in place (all strategies except script).
func (r *Run) retry(f func() error) error {
	var e error
	for a := 0; a < 3; a++ {
		if e = f(); e == nil || (!errors.Is(e, errTimeout) && code(e) != 503) || r.s == "script" {
			return e
		}
		r.sleep(200 * time.Millisecond)
	}
	return e
}
func (r *Run) patch(p string, b any) error {
	return r.retry(func() error { _, e := r.c.Patch(p, b); return e })
}
func (r *Run) create(p string, b any) error {
	return r.retry(func() error {
		_, e := r.c.Post(p, b)
		if code(e) == 409 && r.s != "script" {
			return nil
		}
		return e
	})
}

// cas: read-modify-write guarded by resourceVersion; f returns nil when nothing has to be done.
func (r *Run) cas(p string, f func(o M) M) error {
	for a := 0; a < 8; a++ {
		o, e := r.c.Get(p)
		if e != nil {
			return e
		}
		b := f(o)
		if b == nil {
			return nil
		}
		md, _ := b["metadata"].(M)
		if md == nil {
			md = M{}
			b["metadata"] = md
		}
		md["resourceVersion"] = str(o, "metadata", "resourceVersion")
		_, e = r.c.Patch(p, b)
		if e == nil {
			return nil
		}
		if code(e) == 409 || code(e) == 503 || errors.Is(e, errTimeout) {
			r.sleep(100 * time.Millisecond)
			continue // re-read: the record tells whether the effect is there
		}
		return e
	}
	return errFail
}

func (r *Run) saveLog(b M) error {
	return r.retry(func() error {
		o, e := r.c.Patch(r.incPath(), M{"metadata": M{"resourceVersion": r.rv}, "journal": b})
		if code(e) == 409 { // own lost write or a concurrent responder: reload
			o, e = r.c.Get(r.incPath())
			if e == nil {
				r.log, _ = o["journal"].(M)
				if r.log == nil {
					r.log = M{}
				}
				r.rv = str(o, "metadata", "resourceVersion")
				if ph := str(o, "phase"); ph == "Closed" {
					return nil
				}
				_, e = r.c.Patch(r.incPath(), M{"metadata": M{"resourceVersion": r.rv}, "journal": b})
				if e == nil {
					o, e = r.c.Get(r.incPath())
				}
			}
		}
		if e == nil {
			r.rv = str(o, "metadata", "resourceVersion")
			for k, v := range b {
				r.log[k] = v
			}
		}
		return e
	})
}

// step runs plan (reads state, returns absolute arguments) and act (applies them) under the logging discipline of the strategy.
func (r *Run) step(id string, plan func() (M, error), act func(M) error) error {
	switch r.s {
	case "donelog":
		if e, ok := r.log[id].(M); ok {
			r.mem[id] = e["out"]
			return nil
		}
		a, e := plan()
		if e == nil {
			e = act(a)
		}
		if e != nil {
			return fmt.Errorf("%s: %w", id, e)
		}
		r.mem[id] = a
		return r.saveLog(M{id: M{"phase": "done", "out": a}})
	case "intentlog":
		var a M
		if e, ok := r.log[id].(M); ok {
			a, _ = e["out"].(M)
			if e["phase"] == "done" {
				r.mem[id] = a
				return nil
			}
		} else {
			var e error
			if a, e = plan(); e != nil {
				return fmt.Errorf("%s: %w", id, e)
			}
			b := M{id: M{"phase": "intent", "out": a}}
			if r.pend != "" {
				b[r.pend] = M{"phase": "done", "out": r.mem[r.pend]}
			}
			if e = r.saveLog(b); e != nil {
				return e
			}
		}
		r.mem[id] = a
		r.pend = id
		if e := act(a); e != nil {
			return fmt.Errorf("%s: %w", id, e)
		}
		return nil
	}
	a, e := plan()
	if e == nil && a != nil {
		r.mem[id] = a
		e = act(a)
	}
	if e != nil {
		return fmt.Errorf("%s: %w", id, e)
	}
	return nil
}
func (r *Run) m(id, k string) any { return dig(r.mem, id, k) }

func (r *Run) wait(what string, ok func() (bool, error)) error {
	for a := 0; a < r.limit; a++ {
		if b, e := ok(); e == nil && b {
			return nil
		}
		r.sleep(200 * time.Millisecond)
	}
	return fmt.Errorf("wait %s: %w", what, errFail)
}
func num(v any) int {
	f, ok := v.(float64)
	if !ok {
		i, _ := v.(int)
		return i
	}
	return int(f)
}

func (r *Run) rolled(o M) bool {
	n := num(dig(o, "spec", "replicas"))
	st, _ := o["status"].(M)
	return num(dig(o, "status", "observedGeneration")) >= num(dig(o, "metadata", "generation")) && num(st["updatedReplicas"]) == n && num(st["readyReplicas"]) == n && num(st["replicas"]) == n
}
func (r *Run) waitRolled() error {
	return r.wait("rollout", func() (bool, error) { o, e := r.c.Get(r.depPath()); return e == nil && r.rolled(o), e })
}
func ann(o M, k string) string { return str(o, "metadata", "annotations", k) }
func newCred() string          { b := make([]byte, 8); rand.Read(b); return hex.EncodeToString(b) }

func (r *Run) policy() M {
	return M{"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy", "metadata": M{"name": "quarantine-" + r.i.ID}, "spec": M{"podSelector": M{"matchLabels": M{"quarantine": r.i.ID}}, "policyTypes": []any{"Ingress", "Egress"}}}
}

func (r *Run) Execute() error {
	o, e := r.c.Get(r.incPath())
	if e != nil {
		return e
	}
	np := "/apis/networking.k8s.io/v1/namespaces/" + r.i.NS + "/networkpolicies"
	if str(o, "phase") == "Closed" {
		if r.s == "embedded" || r.s == "intentlog" || r.s == "donelog" { // closure sweep: a stale process may have re-created the policy
			if _, e := r.c.Get(np + "/quarantine-" + r.i.ID); e == nil {
				return r.c.Delete(np+"/quarantine-"+r.i.ID, nil)
			}
		}
		return nil
	}
	r.rv = str(o, "metadata", "resourceVersion")
	if r.log, _ = o["journal"].(M); r.log == nil {
		r.log = M{}
	}
	r.mem = M{}
	ev := core + r.i.NS + "/configmaps"
	emb, ins := r.s == "embedded", r.s == "inspect"

	steps := []func() error{
		// 1 evidence
		func() error {
			return r.step("evidence", func() (M, error) {
				if ins || emb {
					if _, e := r.c.Get(ev + "/evidence-" + r.i.ID); e == nil {
						return nil, nil
					}
				}
				p, e := r.c.Get(r.podPath())
				if e != nil {
					return nil, e
				}
				return M{"uid": str(p, "metadata", "uid"), "node": str(p, "spec", "nodeName"), "started": str(p, "status", "startTime")}, nil
			}, func(a M) error {
				return r.create(ev, M{"metadata": M{"name": "evidence-" + r.i.ID}, "data": a})
			})
		},
		// 2 deny-all policy for quarantined pods
		func() error {
			return r.step("policy", func() (M, error) {
				if ins {
					if _, e := r.c.Get(np + "/quarantine-" + r.i.ID); e == nil {
						return nil, nil
					}
				}
				return M{}, nil
			}, func(M) error { return r.create(np, r.policy()) })
		},
		// 3 cordon the node of the suspect
		func() error {
			if emb {
				return r.cas(r.nodePath(), func(o M) M {
					if ann(o, r.k("cordon")) != "" {
						return nil
					}
					pre := "false"
					if dig(o, "spec", "unschedulable") == true {
						pre = "true"
					}
					return M{"metadata": M{"annotations": M{r.k("cordon"): "pre=" + pre}}, "spec": M{"unschedulable": true}}
				})
			}
			return r.step("cordon", func() (M, error) {
				o, e := r.c.Get(r.nodePath())
				return M{"pre": dig(o, "spec", "unschedulable") == true}, e
			}, func(a M) error {
				if ins && a["pre"] == true {
					return nil
				}
				return r.patch(r.nodePath(), M{"spec": M{"unschedulable": true}})
			})
		},
		// 4 surge by one replica so that capacity is kept while the suspect is removed
		func() error {
			if emb {
				return r.cas(r.depPath(), func(o M) M {
					if ann(o, r.k("surge")) != "" {
						return nil
					}
					n := num(dig(o, "spec", "replicas"))
					return M{"metadata": M{"annotations": M{r.k("surge"): fmt.Sprint(n)}}, "spec": M{"replicas": n + 1}}
				})
			}
			return r.step("surge", func() (M, error) {
				o, e := r.c.Get(r.depPath())
				n := num(dig(o, "spec", "replicas"))
				t := n + 1
				if ins && num(dig(o, "status", "readyReplicas")) > n-1 { // spare capacity already visible without the suspect?
					if _, pe := r.c.Get(r.podPath()); code(pe) == 404 {
						t = n
					}
				}
				return M{"from": n, "to": t}, e
			}, func(a M) error { return r.patch(r.depPath(), M{"spec": M{"replicas": a["to"]}}) })
		},
		r.waitRolled,
		// 5 quarantine label; removing "app" detaches the pod from its Service and ReplicaSet
		func() error {
			return r.step("isolate", func() (M, error) {
				if ins || emb {
					p, e := r.c.Get(r.podPath())
					if code(e) == 404 || (e == nil && (str(p, "metadata", "uid") != r.i.UID || str(p, "metadata", "labels", "quarantine") == r.i.ID)) {
						return nil, nil
					}
				}
				return M{}, nil
			}, func(M) error {
				b := M{"metadata": M{"labels": M{"quarantine": r.i.ID, "app": nil}}}
				if emb || r.s == "intentlog" {
					b["metadata"].(M)["uid"] = r.i.UID
				}
				e := r.patch(r.podPath(), b)
				if code(e) == 404 && r.s == "intentlog" {
					return nil
				}
				return e
			})
		},
		// 6 rotate the credential the suspect could read
		func() error {
			if emb {
				return r.cas(r.secPath(), func(o M) M {
					if ann(o, r.k("rotate")) != "" {
						return nil
					}
					return M{"metadata": M{"annotations": M{r.k("rotate"): "done"}}, "stringData": M{"token": newCred()}}
				})
			}
			return r.step("rotate", func() (M, error) { return M{"token": newCred()}, nil },
				func(a M) error { return r.patch(r.secPath(), M{"stringData": M{"token": a["token"]}}) })
		},
		// 7 roll the Deployment onto the current credential
		func() error {
			if emb {
				s, e := r.c.Get(r.secPath())
				if e != nil {
					return e
				}
				return r.cas(r.depPath(), func(o M) M {
					if str(o, "spec", "template", "metadata", "annotations", "cred") == str(s, "data", "token") {
						return nil
					}
					return M{"spec": M{"template": M{"metadata": M{"annotations": M{"cred": str(s, "data", "token")}}}}}
				})
			}
			return r.step("roll", func() (M, error) {
				s, e := r.c.Get(r.secPath())
				return M{"cred": str(s, "data", "token")}, e
			}, func(a M) error {
				return r.patch(r.depPath(), M{"spec": M{"template": M{"metadata": M{"annotations": M{"cred": a["cred"]}}}}})
			})
		},
		r.waitRolled,
		// 8 delete the suspect
		func() error {
			return r.step("delete", func() (M, error) { return M{}, nil }, func(M) error {
				var b any = M{"gracePeriodSeconds": 0}
				if emb || r.s == "intentlog" || ins {
					b = M{"gracePeriodSeconds": 0, "preconditions": M{"uid": r.i.UID}}
				}
				return r.retry(func() error {
					e := r.c.Delete(r.podPath(), b)
					if c := code(e); (c == 404 || c == 409) && r.s != "script" && r.s != "rerun" {
						return nil
					}
					return e
				})
			})
		},
		// 9 scale back
		func() error {
			if emb {
				return r.cas(r.depPath(), func(o M) M {
					v := ann(o, r.k("surge"))
					if v == "undone" || v == "" {
						return nil
					}
					var n int
					fmt.Sscan(v, &n)
					return M{"metadata": M{"annotations": M{r.k("surge"): "undone"}}, "spec": M{"replicas": n}}
				})
			}
			return r.step("shrink", func() (M, error) { return M{"to": r.m("surge", "from")}, nil },
				func(a M) error { return r.patch(r.depPath(), M{"spec": M{"replicas": a["to"]}}) })
		},
		// 10 uncordon, unless the node was cordoned before the incident
		func() error {
			if emb {
				return r.cas(r.nodePath(), func(o M) M {
					v := ann(o, r.k("cordon"))
					if v == "undone" || v == "" {
						return nil
					}
					b := M{"metadata": M{"annotations": M{r.k("cordon"): "undone"}}}
					if v == "pre=false" {
						b["spec"] = M{"unschedulable": nil}
					}
					return b
				})
			}
			return r.step("uncordon", func() (M, error) { return M{"pre": r.m("cordon", "pre")}, nil }, func(a M) error {
				if a["pre"] == true {
					return nil
				}
				return r.patch(r.nodePath(), M{"spec": M{"unschedulable": nil}})
			})
		},
		// 11 remove the policy
		func() error {
			return r.step("cleanup", func() (M, error) { return M{}, nil }, func(M) error {
				return r.retry(func() error {
					e := r.c.Delete(np+"/quarantine-"+r.i.ID, nil)
					if code(e) == 404 && r.s != "script" {
						return nil
					}
					return e
				})
			})
		},
		// 12 close the incident
		func() error { return r.patch(r.incPath(), M{"phase": "Closed"}) },
	}
	for _, f := range steps {
		if e := f(); e != nil {
			return e
		}
	}
	return nil
}
