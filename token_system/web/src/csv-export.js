// CSV export of rows a page has already loaded (batch P1, first tier: no
// back-end involved). The file has a UTF-8 BOM so that Excel shows Chinese
// correctly, and every cell is quoted when it needs to be.
//
// Exporting only what is on screen is NOT written to the audit log; a back-end
// export job that audits itself is a separate later item (see §11.16).

const BOM = '\ufeff'

// A cell that Excel would run as a formula (=, +, -, @, tab, CR at the start of
// text) gets a leading apostrophe. Real numbers are left alone.
function neutralise(text) {
  if (/^[=+\-@\t\r]/.test(text) && Number.isNaN(Number(text))) return `'${text}`
  return text
}

export function cellText(value) {
  if (value === null || value === undefined) return ''
  if (typeof value === 'boolean') return value ? '是' : '否'
  if (typeof value === 'object') return neutralise(JSON.stringify(value))
  return neutralise(String(value))
}

export function escapeCell(value) {
  const text = cellText(value)
  return /[",\r\n]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text
}

// columns: [{ title, key }] or [{ title, get: (row) => value }]
export function toCSV(columns, rows) {
  const head = columns.map((c) => escapeCell(c.title)).join(',')
  const lines = rows.map((row) => columns.map((c) => escapeCell(typeof c.get === 'function' ? c.get(row) : row?.[c.key])).join(','))
  return BOM + [head, ...lines].join('\r\n') + '\r\n'
}

export function exportFileName(base, now = new Date()) {
  const pad = (n) => String(n).padStart(2, '0')
  const stamp = `${now.getFullYear()}${pad(now.getMonth() + 1)}${pad(now.getDate())}-${pad(now.getHours())}${pad(now.getMinutes())}`
  return `${base}-${stamp}.csv`
}

export function downloadCSV(base, columns, rows) {
  const blob = new Blob([toCSV(columns, rows)], { type: 'text/csv;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = exportFileName(base)
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1500)
}
