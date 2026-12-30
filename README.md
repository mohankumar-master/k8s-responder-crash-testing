# k8s-responder-crash-testing

**CRASH-IR** (Crash-point Recovery Assessment and Safe Handling for Incident Response): a DevSecOps framework for exhaustive crash-point testing of automated containment playbooks in Kubernetes, and recovery with effect-embedded records.
Code and data of the manuscript *CRASH-IR: A DevSecOps Framework for Crash-Point Testing and Safe Recovery of Automated Incident Response in Kubernetes* (Mohan Kumar T G, Sanjay H A).

A containment playbook of twelve mutating API requests is interrupted at every request with six fault classes
(`before`, `after`, `lost`, `reject`, `stale`, `stalecrash`) under six recovery strategies
(`script`, `rerun`, `inspect`, `donelog`, `intentlog`, `embedded`). Eight invariants judge the final state.

| Path | Content |
|---|---|
| `responder/playbook.go` | the playbook and the six recovery strategies |
| `responder/client.go` | minimal Kubernetes REST client with fault injection |
| `responder/sim.go` | tier 1: in-memory model and exhaustive explorer |
| `harness/live.py` | tier 2: live cluster runs with independent observers |
| `ci/` | Jenkins gate (`gate.sh`), ten seeded regressions, commit replay |
| `manifests/lab.yaml` | Incident CRD and responder role |
| `agent/` | small TCP listener/prober used by the harness |
| `cluster/` | three-node k3s cluster in containers |
| `results/` | raw records of all runs and `summary.json` |

## Reproduce

Tier 1 needs only Go (1.22 or newer) and takes seconds:

    cd responder && go build -o responder .
    ./responder sim 0      # fault-free
    ./responder sim 1      # all single faults, all strategies
    ./responder sim 2      # all double crashes

Tier 2 needs Docker, the k3s binary and air-gap images (v1.33.3+k3s1), and Python with `requests` and `PyYAML`.
Build `agent/` as `lab/agent:1` and `responder/` as `lab/responder:1`, import both into the nodes, apply `manifests/lab.yaml`, then

    python3 harness/live.py all        # replay of the crash points, about 90 minutes
    python3 harness/live.py timing     # fault-free and single-crash timing batch

`gunzip -k results/*.gz && python3 analyse.py` rebuilds `results/summary.json`.
A few scripts (`ci/`, `cluster/up.sh`) contain absolute paths of the test machine; adapt them.

**Use a disposable cluster.** The harness cordons nodes and deletes pods.

## Data

- `live.jsonl.gz`: 419 live runs with strategy, fault, initial state, violated invariants, response time, time until the suspect's traffic was cut, client requests, and API trace.
- `timing.jsonl.gz`: 140 runs on the otherwise idle cluster.
- `sim1.jsonl.gz`, `sim2.jsonl.gz`: violated invariants and request counts of every simulated scenario.
- `ci.jsonl.gz`: 45 Jenkins builds with stage times and decisions.

License: Apache-2.0.
