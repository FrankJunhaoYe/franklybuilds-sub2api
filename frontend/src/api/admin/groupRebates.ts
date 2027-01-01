import { apiClient } from '../client'

export interface GroupRebateInput {
  group_id: number
  percent: number
  starts_at: string | null
  ends_at: string
}

export interface GroupRebate extends GroupRebateInput {
  id: number
  group_name: string
  starts_at: string
  status: 'scheduled' | 'active' | 'settling' | 'settled' | 'canceled'
  wallets: number
  charged: number
  expected: number
  paid: number
  skipped: number
}

const path = '/admin/group-rebates'
export const groupRebates = {
  async list() {
    return (await apiClient.get<GroupRebate[]>(path)).data
  },
  async create(input: GroupRebateInput) {
    return (await apiClient.post<{ id: number }>(path, input)).data
  },
  async cancel(id: number) {
    await apiClient.post(path + '/' + id + '/cancel')
  }
}
