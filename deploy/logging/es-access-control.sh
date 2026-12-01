#!/bin/bash
# ES (elasticsearch) 网络访问控制：只允许测试集群 7 个节点 + 本机 docker-proxy 访问 9200
# 落点是 DOCKER-USER（Docker -p 流量走 FORWARD，不经过 INPUT），幂等，可反复执行
# 由 /etc/cron.d/es-firewall 在 @reboot 与每 5 分钟调用
set -u

CHAIN=DOCKER-USER
HOSTIP=10.225.14.82
PORT=9200
ALLOW="10.225.14.28 10.225.14.29 10.225.14.30 10.225.14.31 10.225.14.100 10.225.14.101 10.225.14.102 172.17.0.1"

iptables-nft -S "$CHAIN" >/dev/null 2>&1 || { echo "$(date -Is) DOCKER-USER chain missing, skip"; exit 1; }

for ip in $ALLOW; do
  iptables-nft -C "$CHAIN" -m conntrack --ctstate NEW --ctorigdst "$HOSTIP" --ctorigdstport "$PORT" -s "$ip" -j RETURN 2>/dev/null \
    || iptables-nft -I "$CHAIN" 1 -m conntrack --ctstate NEW --ctorigdst "$HOSTIP" --ctorigdstport "$PORT" -s "$ip" -j RETURN
done

iptables-nft -C "$CHAIN" -m conntrack --ctstate NEW --ctorigdst "$HOSTIP" --ctorigdstport "$PORT" -j DROP 2>/dev/null \
  || iptables-nft -A "$CHAIN" -m conntrack --ctstate NEW --ctorigdst "$HOSTIP" --ctorigdstport "$PORT" -j DROP
