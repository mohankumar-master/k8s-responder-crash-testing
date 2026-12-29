#!/bin/bash
# Stages of the playbook gate. usage: gate.sh STAGE SRC   (STAGE: build faultfree explore image smoke)
set -e; ST=$1; SRC=$2; HERE=$(cd "$(dirname "$0")/.." && pwd); T0=$(date +%s.%N); TAG=lab/responder:ci-${BUILD_NUMBER:-0}
fin(){ echo "$ST $(echo "$(date +%s.%N) - $T0" | bc) $1" >> $WORKSPACE/stages.txt; }
trap 'fin $?' EXIT
judge(){ python3 -c "
import json,sys
v=[r for r in map(json.loads,sys.stdin) if r['violations']]
if v: r=min(v,key=lambda r:len(r['faults'])); print(len(v),'violating scenarios; shortest:',r['faults'] or 'fault-free','maintenance cordon' if r['pre'] else '','->',', '.join(r['violations'])); sys.exit(1)
print('no violation')"; }
case $ST in
 build) cd $SRC; go vet .; CGO_ENABLED=0 go build -ldflags='-s -w' -o responder . ;;
 faultfree) $SRC/responder sim 0 embedded | judge ;;
 explore) ( $SRC/responder sim 1 embedded; $SRC/responder sim 2 embedded ) | judge ;;
 image) cp $HERE/responder/Dockerfile $SRC/; docker build -q -t $TAG $SRC; docker save $TAG -o $HERE/.ci-image.tar; for n in k3s-w1 k3s-w2; do docker exec -i $n ctr -n k8s.io images import - < $HERE/.ci-image.tar | tail -1; done ;;
 smoke) rm -f /tmp/smoke-$BUILD_NUMBER.jsonl; BASE=$((90000+BUILD_NUMBER*10)) RESPONDER_IMAGE=$TAG python3 $HERE/harness/live.py /tmp/smoke-$BUILD_NUMBER '["embedded","",false]' '["embedded","4:after",false]'; cp /tmp/smoke-$BUILD_NUMBER.jsonl $WORKSPACE/smoke.jsonl; judge < /tmp/smoke-$BUILD_NUMBER.jsonl ;;
esac
