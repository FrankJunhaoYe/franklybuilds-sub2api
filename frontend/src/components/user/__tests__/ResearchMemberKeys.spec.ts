import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import ResearchMemberKeys from '../ResearchMemberKeys.vue'

vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key })
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: vi.fn() }) }))

const accessToken = 'test-member-session'
const availableGroup = { id: 2, name: 'Research GPT', platform: 'openai', images: false }
const active = {
  id: 11, group_id: 1, name: 'Existing key &amp; metadata', status: 'active', key: '',
  ip_whitelist: ['192.0.2.0/24'], ip_blacklist: [], quota: 5, quota_used: 2,
  rate_limit_5h: 1, rate_limit_1d: 2, rate_limit_7d: 3,
  usage_5h: 0.25, usage_1d: 0.5, usage_7d: 1, expires_at: '2030-01-01T12:10:50Z'
}
const revoked = { ...active, id: 12, name: 'Revoked key', status: 'disabled' }
const fullKey = 'synthetic-test-secret'
const fetchRequest = vi.fn<typeof fetch>()
const reply = (data: unknown) => new Response(JSON.stringify({ code: 0, data }))
let wrapper: VueWrapper

function action(label: string, root: Pick<VueWrapper, 'findAll'> = wrapper) {
  const button = root.findAll('button').find(button => button.text() === label)
  if (!button) throw new Error('Missing button ' + label)
  return button
}

function expectRequest(url: string, method: string, body?: object) {
  expect(fetchRequest).toHaveBeenLastCalledWith(expect.stringMatching(url + '$'), expect.objectContaining({
    method,
    credentials: 'omit',
    cache: 'no-store',
    body: body && JSON.stringify(body)
  }))
  const request = fetchRequest.mock.lastCall?.[1]
  expect(new Headers(request?.headers).get('Authorization')).toBe('Bearer ' + accessToken)
}

beforeEach(async () => {
  fetchRequest.mockReset().mockResolvedValueOnce(reply({ groups: [availableGroup], keys: [active, revoked] }))
  vi.stubGlobal('fetch', fetchRequest)
  wrapper = mount(ResearchMemberKeys, { props: { session: accessToken }, global: { stubs: { teleport: true } } })
  await flushPromises()
})

afterEach(() => {
  wrapper.unmount()
  vi.unstubAllGlobals()
})

describe('ResearchMemberKeys', () => {
  it('loads secrets only when requested and exposes no edit actions for a revoked key', async () => {
    expectRequest('/research-member/keys', 'GET')
    expect(wrapper.findAll('input')).toHaveLength(0)
    const [existingRow, revokedRow] = wrapper.findAll('li')
    expect(revokedRow.findAll('button').map(button => button.text())).toEqual(['common.delete'])

    fetchRequest.mockResolvedValueOnce(reply({ ...active, key: fullKey }))
    await action('researchWorkspace.keyReveal', existingRow).trigger('click')
    await flushPromises()
    expectRequest('/research-member/keys/11', 'GET')
    expect(wrapper.get<HTMLInputElement>('input[readonly]').element.value).toBe(fullKey)
    await action('common.close').trigger('click')
    expect(wrapper.find('input[readonly]').exists()).toBe(false)
  })

  it('clears IP filters and key limits without resubmitting unrelated fields', async () => {
    await action('common.edit').trigger('click')
    await wrapper.get('textarea').setValue('')
    await wrapper.get('input[type="number"]').setValue('0')
    fetchRequest.mockResolvedValueOnce(reply({ ...active, ip_whitelist: [], quota: 0 }))
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expectRequest('/research-member/keys/11', 'PUT', {
      ip_whitelist: [], ip_blacklist: [], quota: 0,
      rate_limit_5h: 1, rate_limit_1d: 2, rate_limit_7d: 3
    })
  })

  it('uses the row identity for a confirmed quota reset and a confirmed deletion', async () => {
    const [existingRow, revokedRow] = wrapper.findAll('li')
    await action('keys.resetQuotaUsed', existingRow).trigger('click')
    await action('common.cancel').trigger('click')
    expect(fetchRequest).toHaveBeenCalledTimes(1)

    fetchRequest.mockResolvedValueOnce(reply({ ...active, quota_used: 0 }))
    await action('keys.resetQuotaUsed', existingRow).trigger('click')
    await action('keys.reset').trigger('click')
    await flushPromises()
    expectRequest('/research-member/keys/11', 'PUT', { reset_quota: true })

    fetchRequest.mockResolvedValueOnce(reply({ message: 'deleted' }))
    await action('common.delete', revokedRow).trigger('click')
    await action('common.delete', wrapper.get('[role="dialog"]')).trigger('click')
    await flushPromises()
    expectRequest('/research-member/keys/12', 'DELETE')
    expect(wrapper.findAll('li').map(row => row.text())).toEqual([expect.stringContaining('Existing key')])
  })
})
