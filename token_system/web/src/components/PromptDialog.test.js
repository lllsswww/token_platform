import { afterEach, describe, expect, it } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import PromptDialog from './PromptDialog.vue'
import { askText, normalizeText, settleText, textState, textValid } from '../composables/useConfirm'

let wrapper
afterEach(() => {
  settleText(false)
  wrapper?.unmount()
  wrapper = null
})

async function open(opts) {
  wrapper = mount(PromptDialog, { attachTo: document.body })
  const p = askText(opts)
  await flushPromises()
  return { answer: p }
}

describe('askText (pure parts)', () => {
  it('normalizes options and clamps minLength to maxLength', () => {
    const o = normalizeText({ label: 'x', minLength: 500, maxLength: 10, initial: '0123456789ABC' })
    expect(o.maxLength).toBe(10)
    expect(o.minLength).toBe(10)
    expect(o.value).toBe('0123456789')
    expect(o.required).toBe(true)
  })

  it('textValid: required, minLength, maxLength; counts characters, not bytes', () => {
    const s = normalizeText({ required: true, minLength: 4, maxLength: 6 })
    expect(textValid(s, '')).toBe(false)
    expect(textValid(s, '   ')).toBe(false)
    expect(textValid(s, '三个字')).toBe(false)
    expect(textValid(s, '四个中文')).toBe(true)
    expect(textValid(s, ' 四个中文 ')).toBe(true)
    expect(textValid(s, '一二三四五六七')).toBe(false)
    const optional = normalizeText({ required: false })
    expect(textValid(optional, '')).toBe(true)
  })

  it('settleText refuses to submit an invalid value and keeps the dialog open', async () => {
    const p = askText({ required: true, minLength: 3 })
    expect(settleText(true, 'ab')).toBe(false)
    expect(textState.open).toBe(true)
    expect(settleText(true, 'abc')).toBe(true)
    expect(await p).toBe('abc')
  })

  it('a second askText cancels the first with null', async () => {
    const first = askText({ label: 'a' })
    const second = askText({ label: 'b' })
    expect(await first).toBeNull()
    settleText(true, 'ok')
    expect(await second).toBe('ok')
  })
})

describe('PromptDialog', () => {
  it('required: the confirm button is disabled until there is text', async () => {
    const { answer: p } = await open({ title: '驳回', label: '原因', required: true })
    const btn = wrapper.find('button[type="submit"]')
    expect(btn.attributes('disabled')).toBeDefined()
    await wrapper.find('input').setValue('   ')
    expect(btn.attributes('disabled')).toBeDefined()
    await wrapper.find('input').setValue('材料不清晰')
    expect(btn.attributes('disabled')).toBeUndefined()
    await wrapper.find('form').trigger('submit')
    expect(await p).toBe('材料不清晰')
    await flushPromises()
    expect(wrapper.find('form').exists()).toBe(false)
  })

  it('minLength: button stays disabled below the minimum and the count is shown', async () => {
    const { answer: p } = await open({ label: '原因', minLength: 4 })
    await wrapper.find('input').setValue('三个字')
    expect(wrapper.find('button[type="submit"]').attributes('disabled')).toBeDefined()
    expect(wrapper.find('.dlg-count').text()).toContain('至少 4')
    await wrapper.find('input').setValue('四个中文')
    expect(wrapper.find('button[type="submit"]').attributes('disabled')).toBeUndefined()
    settleText(false)
    expect(await p).toBeNull()
  })

  it('Enter submits (single line) and returns the trimmed text', async () => {
    const { answer: p } = await open({ label: '名称', initial: '旧名字' })
    expect(wrapper.find('input').element.value).toBe('旧名字')
    await wrapper.find('input').setValue('  新名字  ')
    await wrapper.find('input').trigger('keydown', { key: 'Enter' })
    expect(await p).toBe('新名字')
  })

  it('Enter does not submit an invalid value', async () => {
    const { answer: p } = await open({ label: '原因', required: true })
    await wrapper.find('input').trigger('keydown', { key: 'Enter' })
    expect(textState.open).toBe(true)
    settleText(false)
    expect(await p).toBeNull()
  })

  it('Esc cancels with null', async () => {
    const { answer: p } = await open({ label: '原因', initial: '已经写了一点' })
    await wrapper.find('.dlg-mask').trigger('keydown', { key: 'Escape' })
    expect(await p).toBeNull()
  })

  it('the cancel button resolves null even when text was typed', async () => {
    const { answer: p } = await open({ label: '原因' })
    await wrapper.find('input').setValue('写了一半')
    await wrapper.find('button.secondary').trigger('click')
    expect(await p).toBeNull()
  })

  it('maxLength is applied to the field', async () => {
    const { answer: p } = await open({ label: '名称', maxLength: 5 })
    expect(wrapper.find('input').attributes('maxlength')).toBe('5')
    settleText(false)
    await p
  })

  it('multiline uses a textarea; plain Enter keeps writing, Ctrl+Enter submits', async () => {
    const { answer: p } = await open({ label: '原因', multiline: true })
    const ta = wrapper.find('textarea')
    expect(ta.exists()).toBe(true)
    await ta.setValue('第一行\n第二行')
    await ta.trigger('keydown', { key: 'Enter' })
    expect(textState.open).toBe(true)
    await ta.trigger('keydown', { key: 'Enter', ctrlKey: true })
    expect(await p).toBe('第一行\n第二行')
  })

  it('reopening starts from the new initial value, not the previous text', async () => {
    const { answer: p1 } = await open({ label: 'a', initial: '甲' })
    await wrapper.find('input').setValue('乙')
    settleText(true, '乙')
    await p1
    await flushPromises()
    const p2 = askText({ label: 'a', initial: '丙' })
    await flushPromises()
    expect(wrapper.find('input').element.value).toBe('丙')
    settleText(false)
    await p2
  })
})
