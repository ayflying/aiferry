import { mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { useSystemStore } from '../stores/system'
import HomeView from './HomeView.vue'

const RouterLinkStub = defineComponent({
  name: 'RouterLink',
  props: {
    to: { type: [String, Object], required: true },
  },
  template: '<a :href="typeof to === \'string\' ? to : \'/login\'"><slot /></a>',
})

describe('HomeView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('渲染品牌信息、交互式协议切换、接入示例与自定义站点说明', async () => {
    const system = useSystemStore()
    vi.spyOn(system, 'load').mockResolvedValue()
    system.apply({
      systemName: 'AiFerry 测试网关',
      serverUrl: 'https://gateway.example.com',
      version: '0.7.56',
      homeContent: '欢迎使用统一模型网关',
      publicHomepageEnabled: true,
    })

    const wrapper = mount(HomeView, {
      global: {
        stubs: {
          RouterLink: RouterLinkStub,
          SiteFooter: true,
        },
      },
    })

    expect(wrapper.text()).toContain('AiFerry 测试网关')
    expect(wrapper.text()).toContain('v0.7.56')
    expect(wrapper.text()).toContain('POST /v1/chat/completions')
    expect(wrapper.text()).toContain('https://gateway.example.com/v1')
    expect(wrapper.text()).toContain('欢迎使用统一模型网关')

    // 切换协议演示标签
    const responsesTab = wrapper.findAll('[role="tab"]').find((el) => el.text() === 'Responses API')
    expect(responsesTab).toBeTruthy()
    await responsesTab!.trigger('click')
    expect(wrapper.text()).toContain('POST /v1/responses')

    // 切换接入代码标签
    const curlTab = wrapper.findAll('[role="tab"]').find((el) => el.text() === 'cURL')
    expect(curlTab).toBeTruthy()
    await curlTab!.trigger('click')
    expect(wrapper.text()).toContain('curl https://gateway.example.com/v1/chat/completions')
  })
})
