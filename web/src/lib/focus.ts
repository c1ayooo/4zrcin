/** Human label for a fact/premise state; "missing" and "withdrawn" stay distinct. */
const STATUS_LABELS: Record<string, string> = {
  recorded: '已记录',
  withdrawn: '已撤回',
  missing: '缺失',
}

export function focusStatusLabel(status: string): string {
  return STATUS_LABELS[status] ?? status
}
