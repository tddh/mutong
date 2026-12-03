// 时间窗筛选共享工具：datetime-local 输入框按浏览器本地时区显示与取值，
// 提交 API 前必须转成带时区的 RFC3339，否则后端按服务器时区（或 UTC）解析，
// 窗口整体偏移一个时区差（复盘历史页曾因此漏掉最近 8 小时的记录）。

// Date → datetime-local 输入值（本地时区，YYYY-MM-DDTHH:mm）。
// 不能用 toISOString().slice(0,16)：那是 UTC 墙钟，+0800 下显示会早 8 小时。
export function toDatetimeLocal(d) {
  if (!(d instanceof Date) || isNaN(d.getTime())) return ''
  const p = (n) => String(n).padStart(2, '0')
  return (
    `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}` +
    `T${p(d.getHours())}:${p(d.getMinutes())}`
  )
}

// datetime-local 输入值 → RFC3339（按浏览器本地时区解释）。
// 已带时区（Z/±hh:mm）的值原样返回；空值返回 ''。
// endBoundary=true 时补到该分钟末尾（xx:yy:59.999）：输入框精度只到分钟，
// 后端 created_at <= end 若按 xx:yy:00 比较，同一分钟内刚生成的记录会被漏掉。
export function localInputToRFC3339(s, { endBoundary = false } = {}) {
  if (!s) return ''
  if (/(Z|[+-]\d{2}:?\d{2})$/.test(s)) return s
  const m = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})(?::(\d{2}))?$/.exec(s)
  if (!m) return s
  const d = new Date(+m[1], +m[2] - 1, +m[3], +m[4], +m[5], +(m[6] || 0))
  if (isNaN(d.getTime())) return ''
  if (endBoundary && !m[6]) d.setSeconds(59, 999)
  return d.toISOString()
}
