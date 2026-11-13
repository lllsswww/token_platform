import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import IdleDialog from './IdleDialog.vue'
import { idleState, startIdleWatch, stopIdleWatch } from '../composables/useIdleSession'

beforeEach(() => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date('2026-11-12T08:00:00Z'))
})

afterEach(() => {
  stopIdleWatch()
  vi.useRealTimers()
})

describe('IdleDialog', () => {
  it('is not in the page until the countdown starts', () => {
    const w = mount(IdleDialog)
    expect(w.find('[role="alertdialog"]').exists()).toBe(false)
    w.unmount()
  })

  it('shows the seconds left, counts down, and "keep using" closes it and restarts the clock', async () => {
    const onTimeout = vi.fn()
    const w = mount(IdleDialog, { attachTo: document.body })
    startIdleWatch({ minutes: 1, onTimeout })

    vi.advanceTimersByTime(30 * 1000)
    await nextTick()
    expect(w.find('[role="alertdialog"]').exists()).toBe(true)
    expect(w.find('[data-idle-remaining]').text()).toBe('30')

    vi.advanceTimersByTime(5 * 1000)
    await nextTick()
    expect(w.find('[data-idle-remaining]').text()).toBe('25')

    await w.find('[data-idle-keep]').trigger('click')
    expect(idleState.warning).toBe(false)
    expect(w.find('[role="alertdialog"]').exists()).toBe(false)

    vi.advanceTimersByTime(29 * 1000)
    await nextTick()
    expect(w.find('[role="alertdialog"]').exists()).toBe(false)
    expect(onTimeout).not.toHaveBeenCalled()
    w.unmount()
  })

  it('without "keep using" the countdown ends in onTimeout and the dialog goes away', async () => {
    const onTimeout = vi.fn()
    const w = mount(IdleDialog, { attachTo: document.body })
    startIdleWatch({ minutes: 1, onTimeout })

    vi.advanceTimersByTime(60 * 1000)
    await nextTick()
    expect(onTimeout).toHaveBeenCalledTimes(1)
    expect(w.find('[role="alertdialog"]').exists()).toBe(false)
    w.unmount()
  })
})
