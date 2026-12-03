import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ResearchWorkspaceView from '../ResearchWorkspaceView.vue'

const { list, overview, keys, revokeKey } = vi.hoisted(() => ({
  list: vi.fn(),
  overview: vi.fn(),
  keys: vi.fn(),
  revokeKey: vi.fn()
}))

vi.mock('@/api/researchWorkspaces', () => ({
  researchWorkspaces: { list, overview, keys, revokeKey }
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn() }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isAdmin: false }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({
  default: { template: '<div><slot /></div>' }
}))
vi.mock('vue-router', () => ({ useRouter: () => ({}) }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key })
}))

describe('ResearchWorkspaceView', () => {
  it('lets an owner revoke a paused member key and reports revoked only after confirmation', async () => {
    const space = { id: 4, name: 'Workspace', monthly_budget: 100, project_budget: 0 }
    const member = { id: 9, name: 'Member', active: true, available: 25, week_used: 0, month_used: 0 }
    const memberKeys = ['active', 'inactive', 'quota_exhausted', 'expired', 'disabled'].map((status, index) => ({
      id: index + 1, group_id: 1, name: 'Key ' + index, status
    }))
    list.mockResolvedValue([space])
    overview.mockResolvedValue({ ...space, month: '2030-01', members: [member], grants: [], groups: [] })
    keys.mockResolvedValueOnce(memberKeys)
    keys.mockResolvedValueOnce(memberKeys.map(key => key.id === 2 ? { ...key, status: 'disabled' } : key))
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const wrapper = mount(ResearchWorkspaceView, { global: { stubs: { teleport: true } } })

    try {
      await flushPromises()
      const manage = wrapper.findAll('button').find(button => button.text() === 'researchWorkspace.manage')
      expect(manage).toBeDefined()
      await manage?.trigger('click')
      await flushPromises()

      const dialog = wrapper.get('[role="dialog"]')
      const rows = dialog.findAll('li')
      expect(rows).toHaveLength(memberKeys.length)
      memberKeys.forEach((key, index) => {
        const label = key.status === 'disabled' ? 'researchWorkspace.revoked' : 'keys.status.' + key.status
        expect(rows[index].text()).toContain(label)
        expect(rows[index].find('button').exists()).toBe(key.status !== 'disabled')
      })

      await rows[1].get('button').trigger('click')
      await flushPromises()
      expect(confirm).toHaveBeenCalledOnce()
      expect(revokeKey).toHaveBeenCalledWith(space.id, member.id, memberKeys[1].id)
      expect(dialog.findAll('li')[1].text()).toContain('researchWorkspace.revoked')
      expect(dialog.findAll('li')[1].find('button').exists()).toBe(false)
    } finally {
      wrapper.unmount()
      confirm.mockRestore()
    }
  })
})
