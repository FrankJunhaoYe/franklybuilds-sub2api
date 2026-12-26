import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ResearchWorkspaceView from '../ResearchWorkspaceView.vue'

const { list, overview, keys, revokeKey, create, deleteAllocationRecord, adminList, adminOverview, adminDeleteMember, auth } = vi.hoisted(() => ({
  list: vi.fn(),
  create: vi.fn(),
  overview: vi.fn(),
  keys: vi.fn(),
  revokeKey: vi.fn(),
  deleteAllocationRecord: vi.fn(),
  adminList: vi.fn(),
  adminOverview: vi.fn(),
  adminDeleteMember: vi.fn(),
  auth: { isAdmin: false, user: { id: 1 } }
}))

vi.mock('@/api/researchWorkspaces', () => ({
  researchWorkspaces: {
    list, overview, keys, revokeKey, create, deleteAllocationRecord,
    groups: vi.fn().mockResolvedValue([]),
    me: vi.fn().mockResolvedValue({ workspace: null, invites: [] }),
    admin: { list: adminList, overview: adminOverview, deleteMember: adminDeleteMember }
  }
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn() }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/components/layout/AppLayout.vue', () => ({
  default: { template: '<div><slot /></div>' }
}))
vi.mock('vue-router', () => ({ useRouter: () => ({}), useRoute: () => ({ query: {} }) }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key })
}))

describe('ResearchWorkspaceView', () => {
  it('only deletes settled allocations after confirmation and keeps the row if the request fails', async () => {
    const space = { id: 7, name: 'Lab', members: [], groups: [] }
    const grant = { member: 'Member', period_start: '2030-01-08', amount: 30, schedule: 'weekly', available: 0, cancelled: true, issued: true }
    const grants = [
      { ...grant, id: 54, rule_id: 9, issued: false },
      { ...grant, id: 55, rule_id: 10, cancelled: false },
      { ...grant, id: 56, rule_id: 11, schedule: 'once', available: 0.001 },
      { ...grant, id: 57, rule_id: 12, schedule: 'once', cancelled: false }
    ]
    list.mockResolvedValueOnce([space])
    overview.mockResolvedValueOnce({ ...space, grants }).mockResolvedValueOnce({ ...space, grants: grants.slice(1) })
    deleteAllocationRecord.mockRejectedValueOnce(new Error('Still settling')).mockResolvedValueOnce(undefined)
    const wrapper = mount(ResearchWorkspaceView, { global: { stubs: { teleport: true, RouterLink: true } } })
    const click = async (label: string) => {
      await wrapper.findAll('button').find(b => b.text() === label)!.trigger('click')
      await flushPromises()
    }
    try {
      await flushPromises()
      await click('researchWorkspace.grants')
      const rows = wrapper.findAll('tbody tr')
      expect(rows.map(row => row.text().includes('researchWorkspace.deleteAllocation'))).toEqual([true, false, false, true])
      expect(rows[1].text()).toContain('researchWorkspace.cancelRule')
      expect(rows[2].text()).toContain('researchWorkspace.reclaim')
      expect(rows[2].text()).toContain('$0.001')
      await click('researchWorkspace.deleteAllocation')
      expect(wrapper.get('[role="dialog"]').text()).toContain('researchWorkspace.deleteAllocationConfirm')
      await click('common.cancel')
      expect(deleteAllocationRecord).not.toHaveBeenCalled()
      await click('researchWorkspace.deleteAllocation')
      await click('common.delete')
      expect(wrapper.get('[role="alert"]').text()).toContain('Still settling')
      expect(wrapper.findAll('tbody tr')).toHaveLength(4)
      await click('common.delete')
      expect(deleteAllocationRecord).toHaveBeenLastCalledWith(7, 54)
      expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
      expect(wrapper.findAll('tbody tr')).toHaveLength(3)
    } finally {
      wrapper.unmount()
    }
  })

  it('creates a project with no budget and ignores legacy budget fields in the overview', async () => {
    auth.isAdmin = true
    const space = { id: 5, owner_id: 1, name: 'Lab', owner_email: 'lab@example.com' }
    adminList.mockResolvedValueOnce([]).mockResolvedValueOnce([space])
    create.mockImplementationOnce(async input => {
      expect({ ...input }).toEqual({ name: space.name, owner_email: space.owner_email, group_ids: [] })
      return space
    })
    adminOverview.mockResolvedValueOnce({
      ...space, month: '2030-01', owner_balance: 50, used: 12,
      monthly_budget: 10, project_budget: 1, base_unallocated: 7, project_unallocated: 1,
      groups: [], grants: [], members: [{ id: 8, name: 'Member', active: true, available: 9 }]
    })
    const wrapper = mount(ResearchWorkspaceView, { global: { stubs: { teleport: true, RouterLink: true } } })
    try {
      await flushPromises()
      await wrapper.findAll('button').find(b => b.text() === 'researchWorkspace.create')!.trigger('click')
      await flushPromises()
      const form = wrapper.get('[role="dialog"] form')
      expect(form.find('input[type="number"]').exists()).toBe(false)
      await form.get('input:not([type])').setValue(space.name)
      await form.get('input[type="email"]').setValue(space.owner_email)
      await form.trigger('submit')
      await flushPromises()
      expect(wrapper.text()).toContain('$12.00')
      expect(wrapper.text()).toContain('$50.00')
      expect(wrapper.text()).toContain('$9.00')
      expect(wrapper.text()).not.toContain('researchWorkspace.baseAvailable')
      expect(wrapper.find('progress').exists()).toBe(false)
      await wrapper.findAll('button').find(b => b.text() === 'researchWorkspace.grant')!.trigger('click')
      expect(wrapper.text()).not.toContain('researchWorkspace.projectAvailable')
      expect(wrapper.get('[role="dialog"]').text()).toContain('researchWorkspace.weekly')
    } finally {
      wrapper.unmount()
      auth.isAdmin = false
    }
  })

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
    const wrapper = mount(ResearchWorkspaceView, { global: { stubs: { teleport: true, RouterLink: true } } })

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

  it('lets a site administrator delete a member of a workspace owned by another user', async () => {
    auth.isAdmin = true
    const space = { id: 4, name: 'Workspace', owner_id: 2, owner_email: 'owner@example.com', monthly_budget: 100, project_budget: 0 }
    const member = { id: 9, name: 'Member', active: false, available: 0, week_used: 0, month_used: 0 }
    const data = { ...space, month: '2030-01', members: [member], grants: [{ id: 8, amount: 2, schedule: 'once', available: 0 }], groups: [] }
    adminList.mockResolvedValue([space])
    adminOverview.mockResolvedValueOnce(data).mockResolvedValueOnce({ ...data, members: [] })
    adminDeleteMember.mockRejectedValueOnce(new Error('Could not delete this member')).mockResolvedValueOnce(undefined)
    const wrapper = mount(ResearchWorkspaceView, { global: { stubs: { teleport: true, RouterLink: true } } })
    const button = (label: string) => {
      const match = wrapper.findAll('button').find(item => item.text() === label)
      if (!match) throw new Error('Missing button ' + label)
      return match
    }

    try {
      await flushPromises()
      const actions = wrapper.findAll('button').map(item => item.text())
      expect(actions).not.toContain('researchWorkspace.manage')
      expect(actions).not.toContain('researchWorkspace.grant')
      expect(actions).not.toContain('researchWorkspace.addMember')
      await button('researchWorkspace.grants').trigger('click')
      expect(wrapper.text()).not.toContain('researchWorkspace.deleteAllocation')
      await button('researchWorkspace.members').trigger('click')

      await button('researchWorkspace.deleteMember').trigger('click')
      expect(wrapper.get('[role="dialog"]').text()).toContain('researchWorkspace.deleteMemberConfirm')
      await button('common.cancel').trigger('click')
      expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
      expect(wrapper.get('tbody').text()).toContain(member.name)
      expect(adminDeleteMember).not.toHaveBeenCalled()

      await button('researchWorkspace.deleteMember').trigger('click')
      await button('common.delete').trigger('click')
      await flushPromises()
      expect(wrapper.get('[role="alert"]').text()).toBe('Could not delete this member')
      expect(wrapper.get('tbody').text()).toContain(member.name)

      await button('common.delete').trigger('click')
      await flushPromises()
      expect(adminDeleteMember).toHaveBeenCalledTimes(2)
      expect(adminDeleteMember).toHaveBeenLastCalledWith(space.id, member.id)
      expect(wrapper.find('[role="dialog"]').exists()).toBe(false)
      expect(wrapper.text()).toContain('researchWorkspace.noMembers')
    } finally {
      wrapper.unmount()
      auth.isAdmin = false
    }
  })
})
