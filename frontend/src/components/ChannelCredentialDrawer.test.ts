import { flushPromises, shallowMount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Channel } from '../api/types'
import ChannelCredentialDrawer from './ChannelCredentialDrawer.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), success: vi.fn(), copy: vi.fn() }))
vi.mock('../lib/clipboard', () => ({ copyText: api.copy }))
vi.mock('../api/client', () => ({ apiGet: api.get, apiPost: api.post, apiPut: vi.fn(), apiDelete: vi.fn() }))
vi.mock('../lib/error', async (importOriginal) => ({ ...(await importOriginal<typeof import('../lib/error')>()), showError: vi.fn(), showSuccess: api.success, showWarning: vi.fn() }))
const Slot = defineComponent({ setup: (_, { slots }) => () => h('div', [slots.label?.(), slots.default?.(), slots.footer?.()]) })
const RadioGroup = defineComponent({ name: 'ElRadioGroup', setup: (_, { slots }) => () => h('div', slots.default?.()) })
const Dialog = defineComponent({ props: ['modelValue', 'title'], setup: (props, { slots }) => () => props.modelValue ? h('section', { 'data-title': props.title }, [slots.default?.(), slots.footer?.()]) : null })
const Button = defineComponent({ props: ['disabled', 'loading'], setup: (props, { slots }) => () => h('button', { disabled: props.disabled || props.loading }, slots.default?.()) })
const channel = { id: 35, name: 'WorkBuddy' } as Channel
function mountDrawer(loginSupported = true) {
  return shallowMount(ChannelCredentialDrawer, { props: { modelValue: true, channel, loginSupported }, global: { stubs: { ChannelLoginDialog: false, ElDrawer: Slot, ElDialog: Dialog, ElButton: Button, ElRadioGroup: RadioGroup } } })
}
function button(wrapper: ReturnType<typeof mountDrawer>, label: string) {
  const result = wrapper.findAll('button').find(item => item.text() === label)
  if (!result) throw new Error(`未找到按钮：${label}`)
  return result
}

beforeEach(() => { vi.useFakeTimers(); api.get.mockResolvedValue([]); api.post.mockReset(); api.success.mockReset() })
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks() })

describe('添加上游密钥', () => {
  it('Codex 默认平台登录，展示设备码并按服务端间隔轮询、到期停止', async () => {
    vi.spyOn(window, 'open').mockReturnValue(null)
    api.post.mockResolvedValueOnce({ state: 'device-state', authUrl: 'https://auth.openai.com/codex/device', userCode: 'ABCD-EFGH', intervalSeconds: 5, expiresInSeconds: 12 })
      .mockResolvedValue({ status: 'pending' })
    const wrapper = mountDrawer()
    await wrapper.setProps({ channel: { ...channel, type: 'codex' }, loginAdapter: 'codex_device' })
    await button(wrapper, '添加密钥').trigger('click')
    expect(wrapper.findComponent({ name: 'ElRadioGroup' }).exists()).toBe(true)
    expect(wrapper.find('[data-title="添加上游密钥"]').findComponent({ name: 'ElInput' }).exists()).toBe(false)
    await button(wrapper, '打开平台登录页').trigger('click')
    await flushPromises()
    const code = wrapper.findAllComponents({ name: 'ElInput' }).find(input => input.attributes('aria-label') === '设备授权用户码')
    expect(code?.props('modelValue')).toBe('ABCD-EFGH')
    await button(wrapper, '复制用户码').trigger('click')
    expect(api.copy).toHaveBeenCalledWith('ABCD-EFGH')
    await vi.advanceTimersByTimeAsync(4999)
    expect(api.post).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(api.post).toHaveBeenLastCalledWith('/channels/35/credentials/login/poll', { state: 'device-state' })
    await vi.advanceTimersByTimeAsync(5000)
    expect(api.post).toHaveBeenCalledTimes(3)
    await vi.advanceTimersByTimeAsync(10000)
    expect(api.post).toHaveBeenCalledTimes(3)
    expect(wrapper.text()).toContain('登录地址已超时')
    wrapper.unmount()
  })

  it('Codex 可切换手动账号 access token 并保留提交值，空值不能追加', async () => {
    const wrapper = mountDrawer()
    await wrapper.setProps({ channel: { ...channel, type: 'codex' }, loginAdapter: 'codex_device' })
    await button(wrapper, '添加密钥').trigger('click')
    wrapper.findComponent({ name: 'ElRadioGroup' }).vm.$emit('update:modelValue', 'manual')
    await flushPromises()
    const dialog = wrapper.find('[data-title="添加上游密钥"]')
    const input = dialog.findComponent({ name: 'ElInput' })
    expect(input.attributes('placeholder')).toContain('账号 access token（非 sk API Key）')
    expect(dialog.text()).toContain('过期后需重新填写')
    expect(dialog.findAll('button')[1]!.attributes('disabled')).toBeDefined()
    input.vm.$emit('update:modelValue', ' account-access-token ')
    await flushPromises()
    await dialog.findAll('button')[1]!.trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/channels/35/credentials', { apiKey: 'account-access-token' })
    expect(wrapper.emitted('changed')).toHaveLength(1)
    wrapper.unmount()
  })

  it.each([true, false, undefined])('Codex 账号是否可重新登录由 canRelogin=%j 决定', async (canRelogin) => {
    const row = { id: 7, index: 1, keyPrefix: 'Codex #1', canRelogin }
    const rowSlots = defineComponent({ setup: (_, { slots }) => () => h('div', slots.default?.({ row })) })
    const wrapper = shallowMount(ChannelCredentialDrawer, {
      props: { modelValue: true, channel: { ...channel, type: 'codex' } },
      global: { stubs: { ChannelLoginDialog: false, ElDrawer: Slot, ElDialog: Dialog, ElButton: Button, ElTable: Slot, ElTableColumn: rowSlots, ElTooltip: Slot } },
    })
    const action = wrapper.find('button[aria-label="重新登录账号 #1"]')
    expect(action.exists()).toBe(canRelogin === true)
    if (canRelogin) {
      vi.spyOn(window, 'open').mockReturnValue(null)
      api.post.mockResolvedValue({ state: 'relogin-state', authUrl: 'https://auth.openai.com/codex/device' })
      await action.trigger('click')
      const dialog = wrapper.find('[data-title="重新登录 · 账号 #1"]')
      expect(dialog.exists()).toBe(true)
      expect(dialog.findComponent({ name: 'ElInput' }).exists()).toBe(false)
      expect(api.post).not.toHaveBeenCalled()
      await button(wrapper, '开始重新登录').trigger('click')
      await flushPromises()
      await button(wrapper, '重新发起登录').trigger('click')
      await flushPromises()
      expect(api.post.mock.calls).toEqual([
        ['/channels/35/credentials/login', { credentialId: 7 }],
        ['/channels/35/credentials/login', { credentialId: 7 }],
      ])
    }
    wrapper.unmount()
  })

  it('设备授权慢请求在有效期结束后完成，不接收迟到凭据', async () => {
    let resolve!: (value: unknown) => void
    vi.spyOn(window, 'open').mockReturnValue(null)
    api.post.mockResolvedValueOnce({ state: 'device', authUrl: 'https://auth.openai.com', intervalSeconds: 3, expiresInSeconds: 4 })
      .mockImplementationOnce(() => new Promise(done => { resolve = done }))
    const wrapper = mountDrawer()
    await button(wrapper, '添加密钥').trigger('click')
    await button(wrapper, '打开平台登录页').trigger('click')
    await flushPromises()
    await vi.advanceTimersByTimeAsync(4000)
    resolve({ status: 'completed' })
    await flushPromises()
    expect(wrapper.emitted('changed')).toBeUndefined()
    expect(api.success).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('登录地址已超时')
    wrapper.unmount()
  })

  it('支持登录的渠道默认展示平台登录，但打开添加弹窗不会自动发起请求', async () => {
    const wrapper = mountDrawer()
    await button(wrapper, '添加密钥').trigger('click')
    expect(wrapper.find('[data-title="添加上游密钥"]').exists()).toBe(true)
    expect(button(wrapper, '打开平台登录页').exists()).toBe(true)
    expect(api.post).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('不支持登录的渠道仅手动添加，并保留管理密钥', async () => {
    const wrapper = mountDrawer(false)
    await wrapper.setProps({ managementKeySupported: true })
    await button(wrapper, '添加密钥').trigger('click')
    expect(wrapper.text()).not.toContain('打开平台登录页')
    const inputs = wrapper.findAllComponents({ name: 'ElInput' })
    inputs[0]!.vm.$emit('update:modelValue', ' key ')
    inputs[1]!.vm.$emit('update:modelValue', ' management ')
    await flushPromises()
    await wrapper.find('[data-title="添加上游密钥"]').findAll('button')[1]!.trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/channels/35/credentials', { apiKey: 'key', managementKey: 'management' })
    expect(wrapper.find('[data-title="添加上游密钥"]').exists()).toBe(false)
    expect(wrapper.emitted('changed')).toHaveLength(1)
    wrapper.unmount()
  })

  it('用户点击时同步预开窗口，完成登录后刷新凭据', async () => {
    const replace = vi.fn()
    const open = vi.spyOn(window, 'open').mockReturnValue({ opener: {}, closed: false, location: { replace }, close: vi.fn() } as unknown as Window)
    api.post.mockResolvedValueOnce({ state: 'state', authUrl: 'https://www.workbuddy.cn/login' }).mockResolvedValueOnce({ status: 'completed' })
    const wrapper = mountDrawer()
    await button(wrapper, '添加密钥').trigger('click')
    await button(wrapper, '打开平台登录页').trigger('click')
    expect(open).toHaveBeenCalledWith('about:blank', '_blank')
    await flushPromises()
    expect(replace).toHaveBeenCalledWith('https://www.workbuddy.cn/login')
    await vi.advanceTimersByTimeAsync(2000)
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/channels/35/credentials/login/poll', { state: 'state' })
    expect(wrapper.emitted('changed')).toHaveLength(1)
    expect(wrapper.find('[data-title="登录上游账号"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('支持登录的渠道仍可切换为手动填写', async () => {
    const wrapper = mountDrawer()
    await button(wrapper, '添加密钥').trigger('click')
    wrapper.findComponent({ name: 'ElRadioGroup' }).vm.$emit('update:modelValue', 'manual')
    await flushPromises()
    expect(wrapper.find('[data-title="添加上游密钥"]').findComponent({ name: 'ElInput' }).exists()).toBe(true)
    expect(wrapper.text()).not.toContain('打开平台登录页')
    expect(api.post).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('慢轮询不重叠，关闭后忽略迟到的完成响应', async () => {
    let resolve!: (value: unknown) => void
    api.post.mockResolvedValueOnce({ state: 'state', authUrl: 'https://www.workbuddy.cn/login' })
      .mockImplementationOnce(() => new Promise(done => { resolve = done }))
    vi.spyOn(window, 'open').mockReturnValue(null)
    const wrapper = mountDrawer()
    await button(wrapper, '添加密钥').trigger('click')
    await button(wrapper, '打开平台登录页').trigger('click')
    await flushPromises()
    await vi.advanceTimersByTimeAsync(6000)
    expect(api.post).toHaveBeenCalledTimes(2)
    await button(wrapper, '关闭').trigger('click')
    resolve({ status: 'completed' })
    await flushPromises()
    expect(wrapper.emitted('changed')).toBeUndefined()
    expect(api.success).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('请求未返回时关闭抽屉，不会重新打开登录弹窗', async () => {
    let resolve!: (value: unknown) => void
    api.post.mockReturnValue(new Promise(done => { resolve = done }))
    const close = vi.fn()
    vi.spyOn(window, 'open').mockReturnValue({ opener: {}, close } as unknown as Window)
    const wrapper = mountDrawer()
    await button(wrapper, '添加密钥').trigger('click')
    await button(wrapper, '打开平台登录页').trigger('click')
    await wrapper.setProps({ modelValue: false })
    resolve({ state: 'stale', authUrl: 'https://www.workbuddy.cn/login' })
    await flushPromises()
    expect(close).toHaveBeenCalledOnce()
    expect(wrapper.find('[data-title="登录上游账号"]').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(4000)
    expect(api.post).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('Antigravity 渠道支持无令牌发起登录、提交回调并支持指定账号重新登录', async () => {
    const row = { id: 9, index: 1, keyPrefix: '3989****', canRelogin: true }
    const rowSlots = defineComponent({ setup: (_, { slots }) => () => h('div', slots.default?.({ row })) })
    vi.spyOn(window, 'open').mockReturnValue(null)
    api.post
      .mockResolvedValueOnce({ state: 'agy-add-state', authUrl: 'https://accounts.google.com/o/oauth2/v2/auth', expiresInSeconds: 600 })
      .mockResolvedValueOnce({ status: 'completed', credentialId: 10, uid: 'new@example.com' })
      .mockResolvedValueOnce({ state: 'agy-relogin-state', authUrl: 'https://accounts.google.com/o/oauth2/v2/auth', expiresInSeconds: 600 })
      .mockResolvedValueOnce({ status: 'completed', credentialId: 9, uid: 'old@example.com' })

    const wrapper = shallowMount(ChannelCredentialDrawer, {
      props: { modelValue: true, channel: { ...channel, type: 'gemini_antigravity' }, loginAdapter: 'antigravity_bridge' },
      global: { stubs: { ChannelLoginDialog: false, ElDrawer: Slot, ElDialog: Dialog, ElButton: Button, ElRadioGroup: RadioGroup, ElTable: Slot, ElTableColumn: rowSlots, ElTooltip: Slot } },
    })
    await button(wrapper, '添加密钥').trigger('click')
    await button(wrapper, '打开平台登录页').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenNthCalledWith(1, '/channels/35/credentials/login')

    const callbackInput = wrapper.findAllComponents({ name: 'ElInput' }).find(input => input.attributes('aria-label') === '授权回调地址')
    expect(callbackInput).toBeDefined()
    callbackInput!.vm.$emit('update:modelValue', 'http://localhost:51121/oauth-callback?code=abc')
    await flushPromises()
    await button(wrapper, '完成登录').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenNthCalledWith(2, '/channels/35/credentials/login/complete', { state: 'agy-add-state', callbackUrl: 'http://localhost:51121/oauth-callback?code=abc', credentialId: undefined })
    expect(api.success).toHaveBeenLastCalledWith('登录成功，凭据已写入该渠道')

    const relogin = wrapper.find('button[aria-label="重新登录账号 #1"]')
    expect(relogin.exists()).toBe(true)
    await relogin.trigger('click')
    await button(wrapper, '开始重新登录').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenNthCalledWith(3, '/channels/35/credentials/login', { credentialId: 9 })

    const reloginInput = wrapper.findAllComponents({ name: 'ElInput' }).find(input => input.attributes('aria-label') === '授权回调地址')
    expect(reloginInput?.props('modelValue')).toBe('')
    reloginInput!.vm.$emit('update:modelValue', 'http://localhost:51121/oauth-callback?code=def')
    await flushPromises()
    await button(wrapper, '完成登录').trigger('click')
    await flushPromises()
    expect(api.post).toHaveBeenNthCalledWith(4, '/channels/35/credentials/login/complete', { state: 'agy-relogin-state', callbackUrl: 'http://localhost:51121/oauth-callback?code=def', credentialId: 9 })
    expect(api.success).toHaveBeenLastCalledWith('重新登录成功，账号凭据已更新')
    wrapper.unmount()
  })
})
