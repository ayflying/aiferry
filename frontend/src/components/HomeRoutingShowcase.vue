<script setup lang="ts">
import { computed, ref } from 'vue'
import { ArrowRightLeft, CheckCircle2, Layers, ShieldAlert } from '@lucide/vue'

type ProtocolKey = 'chat' | 'responses' | 'messages'

interface RouteScenario {
  key: ProtocolKey
  label: string
  endpoint: string
  gatewayAction: string
  primaryChannel: string
  primaryNote: string
  fallbackChannel: string
  fallbackNote: string
  cacheNote: string
}

const scenarios: RouteScenario[] = [
  {
    key: 'chat',
    label: 'Chat Completions',
    endpoint: 'POST /v1/chat/completions',
    gatewayAction: '会话粘性锁定 · 同账号稳态路由',
    primaryChannel: '主渠道 · 优先权重',
    primaryNote: '健康分 98 · 直连转发',
    fallbackChannel: '备用渠道 · 自动接管',
    fallbackNote: '限流或 5xx 时无感切换',
    cacheNote: '保留前缀缓存与推理明细',
  },
  {
    key: 'responses',
    label: 'Responses API',
    endpoint: 'POST /v1/responses',
    gatewayAction: '双向流式协议转换 · 工具参数保真',
    primaryChannel: 'Responses 原生上游',
    primaryNote: '零改写直通 · 事件完整',
    fallbackChannel: 'Chat 兼容上游',
    fallbackNote: '自动桥接工具调用与思考流',
    cacheNote: '同步透传 cached_tokens 统计',
  },
  {
    key: 'messages',
    label: 'Anthropic Messages',
    endpoint: 'POST /v1/messages',
    gatewayAction: '统一密钥鉴权 · 跨协议格式对齐',
    primaryChannel: 'Messages 原生通道',
    primaryNote: '保留工具块与缓存断点',
    fallbackChannel: '多密钥容错池',
    fallbackNote: '单密钥 401/429 隔离不连坐',
    cacheNote: '按公开模型统一折算成本',
  },
]

const activeKey = ref<ProtocolKey>('chat')
const current = computed(() => scenarios.find((item) => item.key === activeKey.value) ?? scenarios[0])
</script>

<template>
  <div class="routing-showcase">
    <div class="protocol-tabs" role="tablist" aria-label="支持协议切换">
      <button
        v-for="item in scenarios"
        :key="item.key"
        type="button"
        role="tab"
        class="protocol-tab"
        :class="{ active: item.key === activeKey }"
        :aria-selected="item.key === activeKey"
        @click="activeKey = item.key"
      >
        {{ item.label }}
      </button>
    </div>

    <div class="route-stage" role="tabpanel">
      <div class="route-node route-entry">
        <span class="node-label">统一入口</span>
        <code class="mono node-code">{{ current.endpoint }}</code>
      </div>

      <div class="route-connector" aria-hidden="true">
        <span class="connector-line" />
        <span class="connector-pill">
          <ArrowRightLeft :size="13" />
          {{ current.gatewayAction }}
        </span>
        <span class="connector-line" />
      </div>

      <div class="route-lanes">
        <div class="lane lane-primary">
          <div class="lane-head">
            <CheckCircle2 :size="15" />
            <strong>{{ current.primaryChannel }}</strong>
          </div>
          <span>{{ current.primaryNote }}</span>
        </div>
        <div class="lane lane-fallback">
          <div class="lane-head">
            <ShieldAlert :size="15" />
            <strong>{{ current.fallbackChannel }}</strong>
          </div>
          <span>{{ current.fallbackNote }}</span>
        </div>
      </div>

      <div class="route-footnote">
        <Layers :size="14" aria-hidden="true" />
        <span>{{ current.cacheNote }}</span>
      </div>
    </div>
  </div>
</template>

<style scoped>
.routing-showcase {
  display: grid;
  gap: 14px;
  margin-top: 22px;
  padding: 16px;
  border: 1px solid #dbe5f0;
  border-radius: 12px;
  background: #f8fbfe;
}

.protocol-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.protocol-tab {
  padding: 6px 12px;
  border: 1px solid #d5e0ec;
  border-radius: 8px;
  color: #465b70;
  background: #ffffff;
  font-size: 12px;
  font-weight: 560;
  cursor: pointer;
  transition: color 150ms ease, border-color 150ms ease, background 150ms ease;
}

.protocol-tab:hover {
  border-color: #93b8e6;
  color: #0b192c;
}

.protocol-tab.active {
  border-color: #0066e6;
  color: #ffffff;
  background: #0066e6;
}

.protocol-tab:focus-visible {
  outline: 2px solid #0066e6;
  outline-offset: 2px;
}

.route-stage {
  display: grid;
  gap: 12px;
}

.route-entry {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 14px;
  border: 1px solid #d5e0ec;
  border-radius: 9px;
  background: #ffffff;
}

.node-label {
  color: #52657a;
  font-size: 12px;
  font-weight: 600;
}

.node-code {
  color: #0066e6;
  font-size: 12px;
  font-weight: 550;
}

.route-connector {
  display: grid;
  grid-template-columns: 1fr auto 1fr;
  align-items: center;
  gap: 10px;
}

.connector-line {
  height: 1px;
  background: linear-gradient(90deg, transparent, #b8cde3, transparent);
}

.connector-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 4px 10px;
  border: 1px solid #c9dcf2;
  border-radius: 999px;
  color: #164b8a;
  background: #edf5ff;
  font-size: 11px;
  font-weight: 560;
}

.route-lanes {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}

.lane {
  display: grid;
  gap: 4px;
  padding: 11px 13px;
  border-radius: 9px;
  background: #ffffff;
}

.lane-primary {
  border: 1px solid #b8e4d7;
}

.lane-fallback {
  border: 1px solid #d7e1ec;
}

.lane-head {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  color: #0b192c;
}

.lane-primary .lane-head svg {
  color: #009975;
}

.lane-fallback .lane-head svg {
  color: #0066e6;
}

.lane > span {
  color: #52657a;
  font-size: 12px;
}

.route-footnote {
  display: flex;
  align-items: center;
  gap: 7px;
  color: #465b70;
  font-size: 12px;
}

.route-footnote svg {
  color: #009975;
  flex-shrink: 0;
}

@media (max-width: 640px) {
  .route-lanes {
    grid-template-columns: 1fr;
  }

  .route-connector {
    grid-template-columns: 1fr;
    justify-items: start;
  }

  .connector-line {
    display: none;
  }
}
</style>
