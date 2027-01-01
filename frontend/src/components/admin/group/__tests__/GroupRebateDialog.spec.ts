import { mount, flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import GroupRebateDialog from '../GroupRebateDialog.vue'

const api = vi.hoisted(() => ({ create: vi.fn(), cancel: vi.fn(), list: vi.fn() }))
vi.mock('@/api/admin/groupRebates', () => ({ groupRebates: api }))
vi.mock('@/api/admin', () => ({ adminAPI: { groups: { getAll: async () => [
  { id: 1, name: 'Standard', status: 'active', subscription_type: 'standard' },
  { id: 2, name: 'Plan', status: 'active', subscription_type: 'subscription' },
  { id: 3, name: 'Off', status: 'disabled', subscription_type: 'standard' }
] } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (k: string) => k, locale: { value: 'en' } }) }))

async function setup() {
  const wrapper = mount(GroupRebateDialog, { global: { stubs: {
    BaseDialog: { template: '<div><slot /></div>' },
    ConfirmDialog: { props: ['show'], template: '<button v-if="show" class="confirm" @click="$emit(\'confirm\')" />' }
  } } })
  await flushPromises()
  return wrapper
}

describe('GroupRebateDialog', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    api.list.mockResolvedValue([])
  })

  it('restricts groups, validates dates, then submits the confirmed local window in UTC', async () => {
    const w = await setup()
    expect(w.findAll('option').map(o => o.text())).toEqual(['admin.groups.rebate.select', 'Standard'])
    await w.get('select').setValue('1')
    await w.get('#rebate-percent').setValue('12.5')
    await w.get('#rebate-start').setValue('2099-02-01T12:00')
    await w.get('#rebate-end').setValue('2099-02-01T11:00')
    await w.get('form').trigger('submit')
    expect(w.get('[role=alert]').text()).toContain('invalidTime')
    await w.get('#rebate-end').setValue('2099-02-01T13:00')
    await w.get('form').trigger('submit')
    expect(api.create).not.toHaveBeenCalled()
    await w.get('.confirm').trigger('click')
    expect(api.create).toHaveBeenCalledWith({ group_id: 1, percent: 12.5,
      starts_at: new Date(2099, 1, 1, 12).toISOString(), ends_at: new Date(2099, 1, 1, 13).toISOString() })
    await flushPromises()
    expect(api.list).toHaveBeenCalledTimes(2)
  })

  it('uses server time for immediate campaigns and shows conflicts', async () => {
    api.create.mockRejectedValueOnce({ reason: 'REBATE_OVERLAP' })
    const w = await setup()
    await w.get('select').setValue('1')
    await w.get('#rebate-percent').setValue('100')
    await w.get('input[type=checkbox]').setValue(true)
    await w.get('#rebate-end').setValue('2099-02-01T13:00')
    await w.get('form').trigger('submit')
    await w.get('.confirm').trigger('click')
    await flushPromises()
    expect(api.create).toHaveBeenCalledWith(expect.objectContaining({ starts_at: null }))
    expect(w.get('[role=alert]').text()).toContain('overlap')
  })

  it('only offers cancellation before start and requires confirmation', async () => {
    const item = { charged: 2, paid: 0, expected: 1, percent: 50, group_name: 'Standard' }
    api.list.mockResolvedValueOnce([{ ...item, id: 7, status: 'scheduled' }, { ...item, id: 8, status: 'active' }])
    const w = await setup()
    expect(w.findAll('article button')).toHaveLength(1)
    await w.get('article button').trigger('click')
    expect(api.cancel).not.toHaveBeenCalled()
    await w.get('.confirm').trigger('click')
    expect(api.cancel).toHaveBeenCalledWith(7)
  })
})
