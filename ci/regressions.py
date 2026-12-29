"""Ten plausible maintenance mistakes in the playbook. Each is a textual change of responder/playbook.go."""
R=[
('R1','cordon recorded in a second request after the effect','''					return M{"metadata": M{"annotations": M{r.k("cordon"): "pre=" + pre}}, "spec": M{"unschedulable": true}}''','''					r.patch(r.nodePath(), M{"spec": M{"unschedulable": true}})
					o2, _ := r.c.Get(r.nodePath())
					o["metadata"].(M)["resourceVersion"] = str(o2, "metadata", "resourceVersion")
					return M{"metadata": M{"annotations": M{r.k("cordon"): "pre=" + pre}}}'''),
('R2','surge not recorded; shrink falls back to process memory','''M{r.k("surge"): fmt.Sprint(n)}''','''M{r.k("other"): fmt.Sprint(n)}'''),
('R3','optimistic concurrency check removed','''		md["resourceVersion"] = str(o, "metadata", "resourceVersion")
		_, e = r.c.Patch(p, b)''','''		_, e = r.c.Patch(p, b)'''),
('R4','missing suspect treated as an error in the isolation step','''if code(e) == 404 || (e == nil &&''','''if e == nil && (true &&'''),
('R5','evidence step no longer checks for an existing record','''				if ins || emb {
					if _, e := r.c.Get(ev''','''				if ins {
					if _, e := r.c.Get(ev'''),
('R6','node always uncordoned, ignoring an earlier maintenance cordon','''					if v == "pre=false" {''','''					if v != "" {'''),
('R7','off-by-one in the recorded replica count','''M{r.k("surge"): fmt.Sprint(n)}''','''M{r.k("surge"): fmt.Sprint(n + 1)}'''),
('R8','incident closed before the clean-up step','''		// 11 remove the policy
''','''		func() error { return r.patch(r.incPath(), M{"phase": "Closed"}) },
'''),
('R9','shrink reads the original replica count from process memory','''					var n int
					fmt.Sscan(v, &n)''','''					n, _ := r.mem["n"].(int)'''),
('R10','rollout wait before isolation removed','''		r.waitRolled,
		// 5''','''		// 5'''),
]
def apply(src,rid):
    for i,_,a,b in R:
        if i==rid:
            assert src.count(a)==1,(rid,src.count(a)); src=src.replace(a,b)
            if rid=='R9': 
                x='''					return M{"metadata": M{"annotations": M{r.k("surge"): fmt.Sprint(n)}}, "spec": M{"replicas": n + 1}}'''; assert src.count(x)==1; src=src.replace(x,'					r.mem["n"] = n\n'+x)
    return src
