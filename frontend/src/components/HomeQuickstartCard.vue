<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { Check, Copy } from '@lucide/vue'

type SdkKey = 'openai' | 'anthropic' | 'curl'

const props = defineProps<{
  baseUrl: string
}>()

const activeSdk = ref<SdkKey>('openai')
const copied = ref(false)
let copyTimer: ReturnType<typeof setTimeout> | undefined

const normalizedBase = computed(() => props.baseUrl.replace(/\/+$/, '') || 'https://your-gateway.example.com')

const snippets = computed<Record<SdkKey, { label: string; filename: string; code: string }>>(() => ({
  openai: {
    label: 'OpenAI SDK',
    filename: 'client.ts',
    code: `import OpenAI from 'openai'

const client = new OpenAI({
  baseURL: '${normalizedBase.value}/v1',
  apiKey: process.env.AIFERRY_API_KEY,
})

const response = await client.chat.completions.create({
  model: 'gpt-4o',
  messages: [{ role: 'user', content: '你好，帮我总结今天的服务状态' }],
})`,
  },
  anthropic: {
    label: 'Anthropic SDK',
    filename: 'messages.ts',
    code: `import Anthropic from '@anthropic-ai/sdk'

const client = new Anthropic({
  baseURL: '${normalizedBase.value}',
  apiKey: process.env.AIFERRY_API_KEY,
})

const message = await client.messages.create({
  model: 'claude-sonnet-4-5',
  max_tokens: 1024,
  messages: [{ role: 'user', content: '检查这段路由规则是否完整' }],
})`,
  },
  curl: {
    label: 'cURL',
    filename: 'request.sh',
    code: `curl ${normalizedBase.value}/v1/chat/completions \\
  -H "Authorization: Bearer $AIFERRY_API_KEY" \\
  -H "Content-Type: application/json" \\
  -d '{
    "model": "gpt-4o",
    "messages": [{"role": "user", "content": "测试连通性"}]
  }'`,
  },
}))

const currentSnippet = computed(() => snippets.value[activeSdk.value])
const sdkKeys: SdkKey[] = ['openai', 'anthropic', 'curl']

async function copyCode() {
  try {
    await navigator.clipboard.writeText(currentSnippet.value.code)
    copied.value = true
    if (copyTimer) clearTimeout(copyTimer)
    copyTimer = setTimeout(() => { copied.value = false }, 2000)
  } catch {
    copied.value = false
  }
}

onBeforeUnmount(() => {
  if (copyTimer) clearTimeout(copyTimer)
})
</script>

<template>
  <div class="quickstart-card">
    <div class="quickstart-header">
      <div class="sdk-tabs" role="tablist" aria-label="接入方式选择">
        <button
          v-for="key in sdkKeys"
          :key="key"
          type="button"
          role="tab"
          class="sdk-tab"
          :class="{ active: activeSdk === key }"
          :aria-selected="activeSdk === key"
          @click="activeSdk = key"
        >
          {{ snippets[key].label }}
        </button>
      </div>

      <button type="button" class="copy-button" @click="copyCode">
        <Check v-if="copied" :size="14" />
        <Copy v-else :size="14" />
        <span>{{ copied ? '已复制' : '复制示例' }}</span>
      </button>
    </div>

    <div class="quickstart-meta">
      <span class="mono">{{ currentSnippet.filename }}</span>
      <span class="meta-tip">无需修改业务逻辑，仅替换地址与密钥</span>
    </div>

    <pre class="quickstart-pre"><code class="mono">{{ currentSnippet.code }}</code></pre>
  </div>
</template>

<style scoped>
.quickstart-card {
  overflow: hidden;
  border: 1px solid rgb(148 184 224 / 20%);
  border-radius: 14px;
  background: #0e2036;
  box-shadow: 0 24px 56px rgb(4 12 24 / 42%);
}

.quickstart-header {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 12px 16px;
  border-bottom: 1px solid rgb(148 184 224 / 14%);
  background: rgb(255 255 255 / 3%);
}

.sdk-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.sdk-tab {
  padding: 6px 11px;
  border: 1px solid transparent;
  border-radius: 7px;
  color: #9fb5cc;
  background: transparent;
  font-size: 12px;
  font-weight: 560;
  cursor: pointer;
  transition: color 150ms ease, background 150ms ease, border-color 150ms ease;
}

.sdk-tab:hover {
  color: #f0f6fc;
  background: rgb(255 255 255 / 6%);
}

.sdk-tab.active {
  border-color: rgb(88 166 255 / 35%);
  color: #ffffff;
  background: rgb(0 102 230 / 28%);
}

.sdk-tab:focus-visible,
.copy-button:focus-visible {
  outline: 2px solid #58a6ff;
  outline-offset: 2px;
}

.copy-button {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 11px;
  border: 1px solid rgb(148 184 224 / 24%);
  border-radius: 7px;
  color: #d6e4f2;
  background: rgb(255 255 255 / 4%);
  font-size: 12px;
  cursor: pointer;
  transition: border-color 150ms ease, background 150ms ease, color 150ms ease;
}

.copy-button:hover {
  border-color: #58a6ff;
  color: #ffffff;
  background: rgb(255 255 255 / 9%);
}

.quickstart-meta {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  padding: 10px 18px;
  border-bottom: 1px solid rgb(148 184 224 / 10%);
  color: #829bb5;
  font-size: 12px;
}

.meta-tip {
  color: #46c8a8;
}

.quickstart-pre {
  margin: 0;
  padding: 18px;
  overflow-x: auto;
  color: #e4eef8;
  line-height: 1.7;
}

.quickstart-pre code {
  font-size: 12.5px;
  white-space: pre;
}
</style>
