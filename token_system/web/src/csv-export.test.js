import { describe, expect, it } from 'vitest'
import { escapeCell, exportFileName, toCSV } from './csv-export'

describe('toCSV', () => {
  it('starts with a UTF-8 BOM so Excel reads Chinese correctly', () => {
    const out = toCSV([{ title: '名称', key: 'name' }], [{ name: '租户甲' }])
    expect(out.charCodeAt(0)).toBe(0xfeff)
    expect(out).toBe('\ufeff名称\r\n租户甲\r\n')
  })

  it('quotes commas, quotes and line breaks', () => {
    expect(escapeCell('a,b')).toBe('"a,b"')
    expect(escapeCell('say "hi"')).toBe('"say ""hi"""')
    expect(escapeCell('line1\nline2')).toBe('"line1\nline2"')
    expect(escapeCell('plain')).toBe('plain')
  })

  it('renders null, booleans, numbers and objects', () => {
    expect(escapeCell(null)).toBe('')
    expect(escapeCell(undefined)).toBe('')
    expect(escapeCell(0)).toBe('0')
    expect(escapeCell(true)).toBe('是')
    expect(escapeCell({ a: 1 })).toBe('"{""a"":1}"')
  })

  it('stops spreadsheet formulas from running but keeps real numbers', () => {
    expect(escapeCell('=SUM(A1:A9)')).toBe("'=SUM(A1:A9)")
    expect(escapeCell('@cmd')).toBe("'@cmd")
    expect(escapeCell('+1+1')).toBe("'+1+1")
    expect(escapeCell('-5')).toBe('-5')
    expect(escapeCell(-5)).toBe('-5')
    expect(escapeCell('-1.5e3')).toBe('-1.5e3')
  })

  it('supports key and get columns and an empty row set', () => {
    const cols = [{ title: 'ID', key: 'id' }, { title: '状态', get: (r) => (r.on ? '开' : '关') }]
    expect(toCSV(cols, [{ id: 1, on: true }, { id: 2, on: false }])).toBe('\ufeffID,状态\r\n1,开\r\n2,关\r\n')
    expect(toCSV(cols, [])).toBe('\ufeffID,状态\r\n')
  })
})

describe('exportFileName', () => {
  it('adds a timestamp and the csv extension', () => {
    expect(exportFileName('审计', new Date(2026, 10, 11, 9, 5))).toBe('审计-20261111-0905.csv')
  })
})
