#!/bin/bash
# three-node k3s cluster (1 control plane, 2 workers), nodes run as privileged containers
set -e
IMGDIR=${IMGDIR:-/home/claude/k3s/images}
docker network inspect k3n >/dev/null 2>&1 || docker network create --subnet 172.30.0.0/24 k3n
run(){ n=$1; ip=$2; shift 2
 docker run -d --name $n --hostname $n --privileged --network k3n --ip $ip --tmpfs /run --tmpfs /var/run \
  -v ${n}-data:/var/lib/rancher/k3s -v ${n}-kubelet:/var/lib/kubelet -v $IMGDIR:/images:ro \
  -e K3S_TOKEN=lab-only-token $EXTRA k3snode "$@"; }
# hosts without CAP_SYS_RESOURCE cannot lower oom_score_adj; ask containerd to clamp it instead
fixoom(){ docker exec $1 sh -c 'd=/var/lib/rancher/k3s/agent/etc/containerd; until [ -s $d/config.toml ]; do sleep 1; done; sed "/cri.v1.runtime.\]\$/a\  restrict_oom_score_adj = true" $d/config.toml > $d/config-v3.toml.tmpl'; docker restart $1 >/dev/null; }
for n in k3s-server k3s-w1 k3s-w2; do docker rm -f $n >/dev/null 2>&1 || true; docker volume rm -f $n-data $n-kubelet >/dev/null; docker volume create $n-data >/dev/null
 docker run --rm --entrypoint sh -v $n-data:/d -v $IMGDIR:/images:ro k3snode -c 'mkdir -p /d/agent/images && cp /images/*.tar /d/agent/images/'; done
EXTRA="-p 127.0.0.1:6443:6443" run k3s-server 172.30.0.10 server --disable=traefik,metrics-server,servicelb,local-storage --disable-cloud-controller --node-taint node-role.kubernetes.io/control-plane=true:NoSchedule --tls-san 127.0.0.1 --write-kubeconfig-mode 644
EXTRA="-e K3S_URL=https://172.30.0.10:6443" run k3s-w1 172.30.0.11 agent
EXTRA="-e K3S_URL=https://172.30.0.10:6443" run k3s-w2 172.30.0.12 agent
for n in k3s-server k3s-w1 k3s-w2; do fixoom $n; done
