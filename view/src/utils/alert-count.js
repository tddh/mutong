// 告警列表计数文案：与「显示已恢复」开关及业务筛选同口径。
// 未勾选显示已恢复时列表只含 firing，保持原「共 N 条活跃告警」语义；
// 勾选后按 status 拆分，避免把 resolved 计入「活跃」。
export function alertCountLabel(alerts, showResolved) {
  const list = Array.isArray(alerts) ? alerts : []
  if (!showResolved) return `共 ${list.length} 条活跃告警`
  const resolved = list.filter((a) => a.status === 'resolved').length
  return `活跃 ${list.length - resolved} 条 · 已恢复 ${resolved} 条`
}