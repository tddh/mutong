#!/bin/bash
# ES 日志索引保留：删除 7 天前的 k8s-logs-/kafka-logs-/redis-logs- 按天索引
# 由 /etc/cron.d/es-index-retention 每日调用；只匹配三种前缀+YYYY.MM.DD 日期格式
set -u
ES_URL="${ES_URL:-http://10.225.14.82:9200}"
RETAIN_DAYS="${RETAIN_DAYS:-7}"
CUTOFF=$(date -d "${RETAIN_DAYS} days ago" +%Y.%m.%d)

curl -s --max-time 10 "$ES_URL/_cat/indices?h=index" | while read -r idx; do
  case "$idx" in
    k8s-logs-[0-9][0-9][0-9][0-9].[0-9][0-9].[0-9][0-9]|kafka-logs-[0-9][0-9][0-9][0-9].[0-9][0-9].[0-9][0-9]|redis-logs-[0-9][0-9][0-9][0-9].[0-9][0-9].[0-9][0-9])
      d="${idx##*-}"
      if [[ "$d" < "$CUTOFF" ]]; then
        echo "$(date -Is) deleting $idx (cutoff $CUTOFF)"
        curl -s --max-time 15 -X DELETE "$ES_URL/$idx"
        echo
      fi
      ;;
  esac
done