import { flushPromises, mount } from '@vue/test-utils'
import { ElDatePicker } from 'element-plus'
import { describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'

const usagePage = {
  items: [] as unknown[],
  summary: { requests: 0, estimatedCost: 0 },
  startAt: '2026-12-08T00:00:00Z',
  endAt: '2026-12-08T23:59:59.999Z',
  total: 0,
  page: 1,
  pageSize: 20,
}

const apiGetMock = vi.fn(async (path: string, _query?: Record<string, unknown>) => (path === '/usage' ? usagePage : []))

vi.mock('../api/client', () => ({
  apiGet: apiGetMock,
}))

vi.mock('../stores/app', () => ({
  useAppStore: () => ({ apiKeys: [], channels: [], loadAPIKeys: vi.fn(), loadChannels: vi.fn() }),
}))

vi.mock('../stores/auth', () => ({
  useAuthStore: () => ({ user: { isAdmin: true, id: 1 } }),
}))

describe('usage page time range picker', () => {
  it('默认时间配置为左侧 00:00:00、右侧 23:59:59，点选日期范围后结束时间落在 23:59:59', async () => {
    const { default: UsageView } = await import('../views/UsageView.vue')
    const wrapper = mount(UsageView, {
      attachTo: document.body,
      global: {
        components: { ElDatePicker },
        stubs: {
          UsageDetailDialog: true,
          ChannelCredentialDisplay: true,
          MobileRecordList: true,
          ResponsiveList: true,
          ElSelect: true,
          ElOption: true,
          ElPagination: true,
          ElTable: true,
          ElTableColumn: true,
        },
        directives: { loading: {} },
      },
    })
    await flushPromises()
    apiGetMock.mockClear()

    const picker = wrapper.findComponent(ElDatePicker)
    expect(picker.exists()).toBe(true)

    const defaultTime = picker.props('defaultTime') as [Date, Date]
    expect(Array.isArray(defaultTime)).toBe(true)
    expect(defaultTime).toHaveLength(2)
    expect([defaultTime[0].getHours(), defaultTime[0].getMinutes(), defaultTime[0].getSeconds(), defaultTime[0].getMilliseconds()]).toEqual([0, 0, 0, 0])
    expect([defaultTime[1].getHours(), defaultTime[1].getMinutes(), defaultTime[1].getSeconds(), defaultTime[1].getMilliseconds()]).toEqual([23, 59, 59, 0])

    // 打开日期面板并点选两个不同日期，验证 Element Plus 实际把右侧时间填为 23:59:59 而不是 00:00:00
    await picker.find('.el-date-editor').trigger('click')
    await nextTick()

    const availableCells = Array.from(document.body.querySelectorAll('.el-date-table td.available')) as HTMLElement[]
    expect(availableCells.length).toBeGreaterThanOrEqual(5)
    availableCells[0].click()
    await nextTick()
    availableCells[2].click()
    await nextTick()

    const confirmBtn = document.body.querySelector('.el-picker-panel__footer .is-plain') as HTMLButtonElement | null
    expect(confirmBtn).not.toBeNull()
    confirmBtn!.click()
    await flushPromises()

    const inputs = picker.findAll('input.el-range-input')
    expect(inputs).toHaveLength(2)
    expect((inputs[0].element as HTMLInputElement).value).toMatch(/00:00:00$/)
    expect((inputs[1].element as HTMLInputElement).value).toMatch(/23:59:59$/)

    // 验证提交给 /usage 的结束时间完整覆盖所选结束日的最后一毫秒
    const usageCalls = apiGetMock.mock.calls.filter(([path]) => path === '/usage')
    expect(usageCalls).toHaveLength(1)
    const lastQuery = usageCalls[0][1] as { startAt: string; endAt: string }
    const start = new Date(lastQuery.startAt)
    const end = new Date(lastQuery.endAt)
    expect([start.getHours(), start.getMinutes(), start.getSeconds(), start.getMilliseconds()]).toEqual([0, 0, 0, 0])
    expect([end.getHours(), end.getMinutes(), end.getSeconds(), end.getMilliseconds()]).toEqual([23, 59, 59, 999])

    wrapper.unmount()
  }, 20000)
})
