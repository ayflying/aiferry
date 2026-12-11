<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { CircleAlert, Coins, Copy, Eye, Gauge, KeyRound, LogIn, Plus, Settings2, Trash2 } from '@lucide/vue'
import { ElMessageBox } from 'element-plus'
import { apiDelete, apiGet, apiPost, apiPut } from '../api/client'
import type { Channel, ChannelCostResult, ChannelCredential, CostSummary, CredentialRevealStatus } from '../api/types'
import { mergeCostSummaries } from '../lib/cost'
import { showError, showSuccess, showWarning } from '../lib/error'
import { copyText } from '../lib/clipboard'
import { formatBalance, formatCost, formatTime, formatNumber, formatUsageValue, usageCurrency } from '../lib/format'
import { channelQueryValueLabel, isUsageMode } from '../lib/channelTypeDisplay'
import { useChannelLogin } from '../composables/useChannelLogin'
import ChannelLoginDialog from './ChannelLoginDialog.vue'
import CredentialRemarkEditor from './CredentialRemarkEditor.vue'

const props = defineProps<{ modelValue: boolean; channel?: Channel; quotaSupported?: boolean; managementKeySupported?: boolean; managementKeyPair?: boolean; loginSupported?: boolean; loginAdapter?: string }>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; changed: []; 'query-quota': [credential: ChannelCredential] }>()

const visible = computed({
  get: () => props.modelValue,
  set: (value: boolean) => emit('update:modelValue', value),
})
const loading = ref(false)
const adding = ref(false)
const addDialogVisible = ref(false)
const addMode = ref<'manual' | 'login'>('manual')
const reloginTarget = ref<ChannelCredential>()
function openAddCredential() {
  reloginTarget.value = undefined
  credentialValue.value = ''
  credentialManagementValue.value = ''
  credentialRemark.value = ''
  addMode.value = loginSupported.value ? 'login' : 'manual'
  addDialogVisible.value = true
}
function openRelogin(item: ChannelCredential) {
  if (item.canRelogin !== true || loginStarting.value) return
  reloginTarget.value = item
  openLogin()
}
function beginCredentialLogin() {
  if (reloginTarget.value) {
    void startLogin({ credentialId: reloginTarget.value.id })
  } else {
    addDialogVisible.value = false
    void startLogin()
  }
}
const querying = ref(false)
const credentialValue = ref('')
const credentialManagementValue = ref('')
const credentialRemark = ref('')
let credentialGeneration = 0
let loadGeneration = 0
function resetCredentials() {
  credentialGeneration += 1
  loadGeneration += 1
  rows.value = []
  loading.value = false
  adding.value = false
}
// 火山 AFP 的管理密钥是 AK/SK 两个值，弹窗内分开输入，保存时合并为 "AK:SK"。
const mgmtDialogVisible = ref(false)
const mgmtDialogTarget = ref<ChannelCredential | null>(null)
const mgmtAccessKeyInput = ref('')
const mgmtSecretKeyInput = ref('')
const mgmtSaving = ref(false)
const rows = ref<ChannelCredential[]>([])
const queryDetails = ref<ChannelCostResult['credentials']>([])
const summaries = ref<CostSummary[]>([])
// 查看完整上游密钥：先查 10 分钟邮箱验证窗口，通过后弹框展示明文；
// 明文只存在组件内存里，抽屉关闭即清空，表格行内始终只显示前缀。
const secretLoading = ref<Record<number, boolean>>({})
const secretDialogVisible = ref(false)
const secretDialogTitle = ref('')
const secretDialogValue = ref('')
const revealDialogVisible = ref(false)
const revealStatus = ref<CredentialRevealStatus | null>(null)
const revealCode = ref('')
const sendingCode = ref(false)
const verifyingCode = ref(false)
const codeCountdown = ref(0)
let codeCountdownTimer: ReturnType<typeof setInterval> | undefined
let pendingRevealId: number | null = null
// 邮箱验证弹窗的提示文案跟随发送状态：打开弹窗不再自动发码，所以未发送时
// 必须明确告诉用户「还需要点一次发送」；已发送时改为说明投递目标。
const revealAlertText = computed(() => {
  if (!revealStatus.value?.emailReady) {
    return '尚未填写邮箱，请先在「个人设置」中填写邮箱后再发送验证码。'
  }
  const target = revealStatus.value.emailMasked || '你的邮箱'
  return codeCountdown.value > 0
    ? `验证码已发送至 ${target}，请查收。`
    : `验证码将发送至 ${target}，点击「发送验证码」后查收。`
})
// 桌面端抽屉要容得下五列（密钥 / 状态 / 费用 / 启用 / 操作），窄于这个宽度 el-table 会出现横向滚动条。
const drawerSize = window.innerWidth <= 600 ? '94%' : '820px'
const usageQuery = computed(() => isUsageMode(props.channel?.costQueryType, props.channel?.costQueryMode))
// usageQuery 表示该渠道的「查询」查的是计数额度（积分/Token）而不是金额。
// WorkBuddy 这类上游没有钱包余额，只有按周期滚动的积分套餐；把积分套上
// 「已用 $0.03」这种货币口径会误导用户，因此计数口径单独走一套文案。
// querySupported 决定「查询」按钮是否可点。旧实现用 costQueryMode === 'none'
// 判定，workbuddy 这类只有积分套餐的渠道因此永远点不动；现在只要渠道类型
// 声明了任意一种查询适配器（金额或计数）就允许查询，真正的失败原因由接口返回。
const querySupported = computed(() => {
  const mode = props.channel?.costQueryMode
  return mode !== undefined && mode !== '' && mode !== 'none'
})
// 各上游密钥可能挂在不同币种账户上，汇总卡片只展示折算合并后的一条，
// 折算到同一货币再求和才是可比口径；每把密钥的原始币种仍保留在下方明细里。
// 计数口径渠道（积分 / Token 用量）另外排除金额行：这类渠道的密钥常同时带网关
// 累计的美元费用与计数值，两者不是同一把尺子，混在一起会出现「USD 积分余额
// 剩余 0.04 积分」这种自相矛盾的汇总。判定用 isUsageMode 而不是
// isCreditsQueryType：后端的 costQueryType 是渠道类型的 valueType（usage/cost），
// 拿它比对适配器名 workbuddy_credits 永远不成立，之前因此漏掉了排除（2026-10-29
// 生产截图里页头多出美元币种标记）。
const mergedSummary = computed(() => mergeCostSummaries(summaries.value, { countersOnly: isUsageMode(props.channel?.costQueryType, props.channel?.costQueryMode) }))
// 计数口径没有货币单位，汇总卡片上不能显示币种标记（XXX），只显示数值。
const summaryCurrencyLabel = computed(() => (mergedSummary.value?.currency || '').toUpperCase() === usageCurrency ? '' : mergedSummary.value?.currency || '')
const queryLabel = computed(() => {
  return `查询${channelQueryValueLabel(props.channel?.costQueryType, props.channel?.costQueryMode)}`
})

const loginSupported = computed(() => props.loginSupported === true || props.loginAdapter === 'codex_device')
const codexChannel = computed(() => props.channel?.type === 'codex' || props.loginAdapter === 'codex_device')
const {
  visible: loginDialogVisible, starting: loginStarting, session: loginSession,
  error: loginError, elapsed: loginElapsed, expiresIn: loginExpiresIn, open: openLogin, start: startLogin,
} = useChannelLogin(() => props.channel?.id, () => props.modelValue, async () => {
  await load(true)
  emit('changed')
})
watch(() => props.modelValue, (open) => {
  if (open) void load(true)
  else {
    resetCredentials()
    clearRevealState()
    addDialogVisible.value = false
    loginDialogVisible.value = false
  }
})
watch(() => props.channel?.id, () => {
  resetCredentials()
  addDialogVisible.value = false
  loginDialogVisible.value = false
  if (visible.value) {
    clearRevealState()
    void load(true)
  }
})
onBeforeUnmount(() => {
  resetCredentials()
  stopCodeCountdown()
})

function clearRevealState() {
  pendingRevealId = null
  revealDialogVisible.value = false
  revealCode.value = ''
  secretDialogVisible.value = false
  secretDialogTitle.value = ''
  secretDialogValue.value = ''
  secretLoading.value = {}
  stopCodeCountdown()
}

async function load(resetDetails = false) {
  if (!props.channel) return
  const channelID = props.channel.id
  const generation = ++loadGeneration
  loading.value = true
  if (resetDetails) {
    queryDetails.value = []
    summaries.value = props.channel.costSummaries || []
  }
  try {
    const result = await apiGet<ChannelCredential[]>(`/channels/${channelID}/credentials`)
    if (generation === loadGeneration && props.channel?.id === channelID) rows.value = result
  } catch (error) {
    if (generation === loadGeneration) showError(error, '加载上游密钥失败')
  } finally {
    if (generation === loadGeneration) loading.value = false
  }
}

async function addCredential() {
  if (!props.channel || !credentialValue.value.trim() || adding.value) return
  if (Array.from(credentialRemark.value).length > 500) {
    showWarning('备注不能超过 500 字符')
    return
  }
  const channelID = props.channel.id
  const generation = credentialGeneration
  adding.value = true
  try {
    const payload: Record<string, string> = { apiKey: credentialValue.value.trim() }
    if (credentialManagementValue.value.trim()) payload.managementKey = credentialManagementValue.value.trim()
    if (credentialRemark.value) payload.remark = credentialRemark.value
    await apiPost(`/channels/${channelID}/credentials`, payload)
    if (generation !== credentialGeneration || props.channel?.id !== channelID) return
    credentialValue.value = ''
    credentialManagementValue.value = ''
    credentialRemark.value = ''
    addDialogVisible.value = false
    showSuccess('上游密钥已追加')
    await load(true)
    if (generation === credentialGeneration) emit('changed')
  } catch (error) {
    if (generation === credentialGeneration) showError(error, '追加上游密钥失败')
  } finally {
    if (generation === credentialGeneration) adding.value = false
  }
}

// setManagementKey 为单把凭证设置管理密钥。火山渠道（managementKeyPair）
// 弹出 AK/SK 两个独立输入框；其余类型保持单输入框弹窗。
// 传空白时确认后清除该凭证的管理密钥，回退渠道级共享。
async function setManagementKey(item: ChannelCredential) {
  if (!props.channel) return
  if (props.managementKeyPair) {
    mgmtDialogTarget.value = item
    mgmtAccessKeyInput.value = ''
    mgmtSecretKeyInput.value = ''
    mgmtDialogVisible.value = true
    return
  }
  let value: string
  try {
    const result = await ElMessageBox.prompt(
      item.hasManagementKey
        ? `该密钥已配置管理密钥，输入新值将覆盖；留空并确认则清除，清除后回退渠道级管理密钥。`
        : `为该上游账号配置管理密钥（用于查询该账号的用量/余额），留空取消。`,
      `管理密钥 · #${item.index} ${item.keyPrefix}`,
      {
        type: 'warning',
        confirmButtonText: '保存',
        cancelButtonText: '取消',
        inputPlaceholder: item.hasManagementKey ? '已配置（输入新值覆盖，留空清除）' : '粘贴上游管理密钥',
        inputType: 'password',
        inputValue: '',
      },
    )
    value = (result.value || '').trim()
  } catch (error) {
    if (error !== 'cancel') showError(error, '打开管理密钥输入失败')
    return
  }
  await saveManagementKey(item, value)
}

async function saveManagementKey(item: ChannelCredential, value: string) {
  if (!props.channel) return
  try {
    await apiPut(`/channels/${props.channel.id}/credentials/${item.id}/management-key`, { managementKey: value })
    item.hasManagementKey = value !== ''
    showSuccess(value ? '管理密钥已保存' : '管理密钥已清除，回退渠道级')
  } catch (error) {
    showError(error, '保存管理密钥失败')
  }
}

// saveManagementKeyPair 保存火山 AK/SK 对话框：两个值都必须填写；
// 两栏全空视为取消，任意一栏为空提示补全。
async function saveManagementKeyPair() {
  const item = mgmtDialogTarget.value
  if (!item) return
  const accessKey = mgmtAccessKeyInput.value.trim()
  const secretKey = mgmtSecretKeyInput.value.trim()
  if (!accessKey && !secretKey) {
    mgmtDialogVisible.value = false
    return
  }
  if (!accessKey || !secretKey) {
    showWarning('Access Key 和 Secret Key 需要都填写')
    return
  }
  mgmtSaving.value = true
  try {
    await saveManagementKey(item, `${accessKey}:${secretKey}`)
    mgmtDialogVisible.value = false
  } finally {
    mgmtSaving.value = false
  }
}

async function setStatus(item: ChannelCredential, enabled: boolean) {
  if (!props.channel) return
  try {
    await apiPut(`/channels/${props.channel.id}/credentials/${item.id}/status`, { status: enabled ? 1 : 0 })
    item.status = enabled ? 1 : 0
    if (enabled) {
      item.autoDisabled = false
      item.autoDisabledReason = ''
    }
    showSuccess(enabled ? '上游密钥已启用' : '上游密钥已停用')
    emit('changed')
  } catch (error) {
    showError(error, '更新上游密钥状态失败')
  }
}

async function remove(item: ChannelCredential) {
  if (!props.channel) return
  try {
    await ElMessageBox.confirm(`删除上游密钥 #${item.index}（${item.keyPrefix}）？编号按创建顺序固定、删除后不重排；固定使用该密钥的访问密钥会在下次请求重新选择。`, '删除上游密钥', {
      type: 'warning', confirmButtonText: '删除', cancelButtonText: '取消',
    })
    await apiDelete(`/channels/${props.channel.id}/credentials/${item.id}`)
    showSuccess('上游密钥已删除')
    await load(true)
    emit('changed')
  } catch (error) {
    if (error !== 'cancel') showError(error, '删除上游密钥失败')
  }
}

async function queryCosts() {
  if (!props.channel) return
  querying.value = true
  try {
    const result = await apiPost<ChannelCostResult>(`/channels/${props.channel.id}/costs/query`, {})
    queryDetails.value = result.credentials || []
    summaries.value = result.summaries || []
    const failures = queryDetails.value.filter((item) => item.error).length
    const valueLabel = channelQueryValueLabel(props.channel?.costQueryType, props.channel?.costQueryMode)
    showSuccess(failures ? `${valueLabel}查询完成，${failures} 个密钥失败` : `${valueLabel}查询完成`)
    await load(false)
    emit('changed')
  } catch (error) {
    showError(error, usageQuery.value ? `查询上游${channelQueryValueLabel(props.channel?.costQueryType, props.channel?.costQueryMode)}失败` : '查询上游费用失败')
  } finally {
    querying.value = false
  }
}

function statusText(item: ChannelCredential) {
  if (item.autoDisabled) return '自动禁用'
  return item.status === 1 ? '启用' : '手动停用'
}

function autoDisabledDetail(item: ChannelCredential) {
  const lines = [item.autoDisabledReason || '该密钥被系统自动禁用']
  if (item.autoDisabledAt) lines.push(`禁用时间：${formatTime(item.autoDisabledAt)}`)
  return lines.join('\n')
}

function authExpiredDetail(item: ChannelCredential) {
  const lines = [item.authExpiredReason || '账号登录已过期或上游认证失败（401）']
  const expiredAt = item.authExpiredAt || item.autoDisabledAt
  if (expiredAt) lines.push(`失效时间：${formatTime(expiredAt)}`)
  if (item.tokenExpiresAt) lines.push(`令牌有效期：${formatTime(item.tokenExpiresAt)}`)
  if (item.canRelogin) lines.push('请点击右侧「重新登录」按钮刷新凭据')
  return lines.join('\n')
}

function costDetail(item: ChannelCredential) {
  return queryDetails.value.find((detail) => detail.credentialId === item.id)
}

// isCreditsCurrency 判断某个上游余额是不是计数口径（积分/用量）。
// 计数口径只显示数值与单位，不加货币符号，也不折算汇率。
function isCreditsCurrency(currency?: string | null) {
  return (currency || '').toUpperCase() === usageCurrency
}

// creditBalanceText 是计数口径的「余额」文案。后端把积分余额写在
// remainingAmount（兼容渠道级的「余额」语义），但展示上必须叫「积分余额」，
// 否则用户会以为这是一笔现金。
function creditBalanceText(value?: number | null) {
  return value === undefined || value === null ? '—' : formatUsageValue(value)
}

// creditUsedText 是计数口径的「已用」文案：WorkBuddy 的周期已用积分。
function creditUsedText(value?: number | null) {
  return value === undefined || value === null ? '—' : formatUsageValue(value)
}

// hasNumber 判断这一项是否真的有数值。后端把「没有数据」写成 JSON null，
// 只判断 !== undefined 会把 null 当成有值，渲染出「用量 — kToken」这种残片
// （2026-10-27 生产截图），所以统一用数值类型判断。
function hasNumber(value?: number | null) {
  return typeof value === 'number' && Number.isFinite(value)
}

function secretLabel(item: ChannelCredential) {
  return `#${item.index} ${item.keyPrefix}`
}

// openSecret 查看完整上游密钥：走 10 分钟验证窗口，通过后弹框展示。
async function openSecret(item: ChannelCredential) {
  if (!props.channel) return
  secretLoading.value = { ...secretLoading.value, [item.id]: true }
  try {
    const status = await apiGet<CredentialRevealStatus>('/credential-reveal/status')
    if (status.verified) {
      await showSecretDialog(item)
      return
    }
    revealStatus.value = status
    revealCode.value = ''
    pendingRevealId = item.id
    revealDialogVisible.value = true
    // 打开弹窗不自动发码：发码是一次真实邮件投递，必须由用户点「发送验证码」触发，
    // 否则每打开一次弹窗就发一封。若上一次发送仍在后端冷却期内，用服务端返回的
    // 剩余秒数恢复倒计时，避免按钮看起来可点、点下去却被「发送太频繁」拒绝。
    startCodeCountdown(status.codeCooldownSeconds ?? 0)
  } catch (error) {
    showError(error, '检查邮箱验证状态失败')
  } finally {
    secretLoading.value = { ...secretLoading.value, [item.id]: false }
  }
}

async function showSecretDialog(item: ChannelCredential) {
  if (!props.channel) return
  secretLoading.value = { ...secretLoading.value, [item.id]: true }
  try {
    const result = await apiGet<{ key: string }>(`/channels/${props.channel.id}/credentials/${item.id}/secret`)
    secretDialogTitle.value = secretLabel(item)
    secretDialogValue.value = result.key
    secretDialogVisible.value = true
  } catch (error) {
    showError(error, '查看完整密钥失败')
  } finally {
    secretLoading.value = { ...secretLoading.value, [item.id]: false }
  }
}

async function copySecretDialog() {
  if (!secretDialogValue.value) return
  try {
    await copyText(secretDialogValue.value)
    showSuccess('完整密钥已复制')
  } catch (error) {
    showError(error, '复制完整密钥失败')
  }
}

async function sendRevealCode() {
  if (sendingCode.value || codeCountdown.value > 0) return
  sendingCode.value = true
  try {
    const status = await apiPost<CredentialRevealStatus>('/credential-reveal/code')
    revealStatus.value = status
    showSuccess('验证码已发送，请查收邮箱')
    // 冷却以内为准：前端倒计时与后端 SetNX 冷却共用同一份剩余秒数。
    startCodeCountdown(status.codeCooldownSeconds ?? 60)
  } catch (error) {
    showError(error, '发送验证码失败')
  } finally {
    sendingCode.value = false
  }
}

async function verifyRevealCode() {
  const code = revealCode.value.trim()
  if (!/^\d{6}$/.test(code)) {
    showWarning('请输入 6 位验证码')
    return
  }
  verifyingCode.value = true
  try {
    revealStatus.value = await apiPost<CredentialRevealStatus>('/credential-reveal/verify', { code })
    revealDialogVisible.value = false
    revealCode.value = ''
    const item = rows.value.find((row) => row.id === pendingRevealId)
    pendingRevealId = null
    if (item) await showSecretDialog(item)
  } catch (error) {
    showError(error, '验证码校验失败')
  } finally {
    verifyingCode.value = false
  }
}

function startCodeCountdown(seconds: number) {
  stopCodeCountdown()
  // 0 或负数表示当前不在冷却期：停在「可以发送」状态，不启动计时器，
  // 否则计时器会在 0 下面多跑一拍才停。
  if (seconds <= 0) return
  codeCountdown.value = seconds
  codeCountdownTimer = setInterval(() => {
    codeCountdown.value -= 1
    if (codeCountdown.value <= 0) stopCodeCountdown()
  }, 1000)
}

function stopCodeCountdown() {
  if (codeCountdownTimer) {
    clearInterval(codeCountdownTimer)
    codeCountdownTimer = undefined
  }
  codeCountdown.value = 0
}
</script>

<template>
  <el-drawer v-model="visible" :title="`上游密钥 · ${channel?.name || ''}`" :size="drawerSize" destroy-on-close>
    <div class="credential-toolbar">
      <el-button type="primary" :icon="Plus" :disabled="loginStarting" @click="openAddCredential">添加密钥</el-button>
      <el-button :icon="Coins" :loading="querying" :disabled="!querySupported" @click="queryCosts">{{ queryLabel }}</el-button>
    </div>

    <div v-if="mergedSummary" class="cost-summary-grid">
      <div class="summary-item">
        <strong v-if="summaryCurrencyLabel">{{ summaryCurrencyLabel }}</strong>
        <template v-if="!usageQuery">
          <span v-if="mergedSummary.usedAmount !== undefined">已用 {{ formatCost(mergedSummary.usedAmount, mergedSummary.currency) }}</span>
          <span v-if="mergedSummary.remainingAmount !== undefined">余额 {{ formatBalance(mergedSummary.remainingAmount, mergedSummary.currency) }}</span>
        </template>
        <template v-else>
        <!-- 计数口径：说「剩余」就必须取余额（remainingAmount）。早期这里优先取
             usage，而 usage 曾被后端镜像成「已用」，于是把三把密钥的已用合计
             542.48 当成余额显示（2026-10-29 生产截图）。用量（usage）只在没有
             余额字段时才作为兜底。 -->
        <template v-if="mergedSummary.usage !== undefined || mergedSummary.remainingAmount !== undefined || mergedSummary.usedAmount !== undefined">
          <span>{{ mergedSummary.usageType || '用量' }} 剩余 {{ creditBalanceText(mergedSummary.remainingAmount ?? mergedSummary.usage ?? mergedSummary.usedAmount) }} {{ mergedSummary.usageUnit || 'kToken' }}<small v-if="mergedSummary.usageDimension"> · {{ mergedSummary.usageDimension }}</small></span>
        </template>
        </template>
      </div>
    </div>

    <div v-loading="loading" class="credential-table">
      <el-table :data="rows" row-key="id" size="small">
        <el-table-column label="上游密钥" min-width="146"><template #default="{ row }"><span class="mono key-prefix"><el-tooltip content="固定序号：按创建顺序编号（含已删密钥占位），与用量明细的「渠道 #N」一致；删除后不重排" placement="top"><span class="cred-index">#{{ row.index }}</span></el-tooltip><KeyRound :size="14" />{{ row.keyPrefix }}<el-tooltip v-if="props.managementKeySupported && row.hasManagementKey" content="已配置该账号的管理密钥"><span class="mgmt-badge">管</span></el-tooltip></span>
          <CredentialRemarkEditor
            v-if="channel && visible" :key="`${channel.id}:${row.id}`"
            :channel-id="channel.id" :credential-id="row.id" :remark="row.remark || ''"
            @saved="row.remark = $event; emit('changed')"
          />
        </template></el-table-column>
        <el-table-column label="状态" min-width="126"><template #default="{ row }"><el-tooltip v-if="row.authExpired" :content="authExpiredDetail(row)" placement="top-start" popper-class="credential-detail-popper"><div class="credential-status"><span class="status-dot failed">{{ row.autoDisabled ? '已过期 · 已停用' : '已过期' }}</span><small v-if="row.authExpiredAt || row.autoDisabledAt">{{ formatTime(row.authExpiredAt || row.autoDisabledAt) }}</small></div></el-tooltip><el-tooltip v-else-if="row.autoDisabled" :content="autoDisabledDetail(row)" placement="top-start" popper-class="credential-detail-popper"><div class="credential-status"><span class="status-dot warning">自动禁用</span><small v-if="row.autoDisabledAt">{{ formatTime(row.autoDisabledAt) }}</small></div></el-tooltip><el-tooltip v-else-if="row.tokenExpiresAt" :content="`令牌有效期至：${formatTime(row.tokenExpiresAt)}`" placement="top-start"><span class="status-dot" :class="row.status === 1 ? 'success' : ''">{{ statusText(row) }}</span></el-tooltip><span v-else class="status-dot" :class="row.status === 1 ? 'success' : ''">{{ statusText(row) }}</span></template></el-table-column>
        <el-table-column :label="usageQuery ? '积分与额度' : '费用与余额'" min-width="150"><template #default="{ row }"><div class="cost-state"><template v-if="costDetail(row)?.error"><el-tooltip :content="costDetail(row)?.error" placement="top-start" popper-class="credential-detail-popper"><span class="danger-text clamp-lines">{{ costDetail(row)?.error }}</span></el-tooltip></template><template v-else>
          <template v-if="!usageQuery"><span v-if="hasNumber(row.lastCostUsed)">已用 {{ formatCost(row.lastCostUsed, row.lastCostCurrency) }}</span><span v-if="hasNumber(row.lastCostRemaining)">余额 {{ formatBalance(row.lastCostRemaining, row.lastCostCurrency) }}</span></template>
          <template v-else>
            <!-- 计数口径：后端把「积分余额」写在 lastCostRemaining、周期已用写在
                 lastCostUsed；这里按「积分余额 / 已用积分」说人话，不套货币符号。
                 每一项都先确认是真数值，null/undefined 不渲染，避免出现「— kToken」。 -->
            <span v-if="isCreditsCurrency(row.lastCostCurrency) && hasNumber(row.lastCostRemaining)">积分余额 {{ creditBalanceText(row.lastCostRemaining) }}</span>
            <span v-if="isCreditsCurrency(row.lastCostCurrency) && hasNumber(row.lastCostUsed)">已用 {{ creditUsedText(row.lastCostUsed) }}</span>
            <span v-if="!isCreditsCurrency(row.lastCostCurrency) && hasNumber(row.lastCostUsage ?? row.lastCostUsed)">{{ row.lastCostUsageType || '用量' }} {{ formatNumber(row.lastCostUsage ?? row.lastCostUsed) }} {{ row.lastCostUsageUnit || 'kToken' }}<small v-if="row.lastCostUsageDimension"> · {{ row.lastCostUsageDimension }}</small></span>
          </template>
          <small v-if="row.lastCostAt">{{ formatTime(row.lastCostAt) }}</small>
          <span v-if="!hasNumber(row.lastCostUsed) && !hasNumber(row.lastCostRemaining) && !hasNumber(row.lastCostUsage)" class="muted">尚未查询</span>
        </template></div></template></el-table-column>
        <el-table-column label="启用" width="64" align="center"><template #default="{ row }"><el-switch :model-value="row.status === 1" @update:model-value="setStatus(row, $event)" /></template></el-table-column>
        <el-table-column label="操作" width="168" align="center"><template #default="{ row }"><div class="row-actions"><el-tooltip content="查看完整密钥"><button class="icon-button" type="button" :aria-label="`查看 ${row.keyPrefix}`" :disabled="secretLoading[row.id]" @click="openSecret(row)"><Eye :size="16" /></button></el-tooltip><el-tooltip v-if="props.managementKeySupported" content="设置/清除该账号的管理密钥"><button class="icon-button" type="button" :aria-label="`设置 ${row.keyPrefix} 管理密钥`" @click="setManagementKey(row)"><Settings2 :size="16" /></button></el-tooltip><el-tooltip v-if="props.quotaSupported" content="查询全部账号的套餐额度"><button class="icon-button" type="button" :aria-label="`查询全部账号的套餐额度`" @click="emit('query-quota', row)"><Gauge :size="16" /></button></el-tooltip><el-tooltip v-if="row.canRelogin === true" :content="row.authExpired ? '账号已过期，点击重新登录刷新凭据' : '重新登录'"><button class="icon-button" :class="{ 'expired-relogin': row.authExpired }" type="button" :aria-label="`重新登录账号 #${row.index}`" :disabled="loginStarting" @click="openRelogin(row)"><LogIn :size="16" /></button></el-tooltip><el-tooltip content="删除上游密钥"><button class="icon-button danger" type="button" :aria-label="`删除 ${row.keyPrefix}`" @click="remove(row)"><Trash2 :size="16" /></button></el-tooltip></div></template></el-table-column>
      </el-table>
      <div v-if="!loading && !rows.length" class="credential-empty"><CircleAlert :size="18" /><span>{{ codexChannel ? '当前渠道还没有账号，请点「添加密钥」选择平台登录或手动填写账号 access token' : loginSupported ? '当前渠道还没有上游密钥，请点「添加密钥」选择平台登录或手动填写 API Key' : '当前渠道没有可管理的上游密钥' }}</span></div>
    </div>

    <div v-if="props.managementKeySupported && queryDetails.some(item => item.shared)" class="shared-balance">
      <strong>管理密钥共享余额</strong>
      <span v-for="item in queryDetails.filter(detail => detail.shared)" :key="item.queriedAt">{{ item.remainingAmount === undefined ? '未返回余额' : isCreditsCurrency(item.currency) ? `${creditBalanceText(item.remainingAmount)} 积分` : formatBalance(item.remainingAmount, item.currency) }}</span>
    </div>

    <el-dialog v-model="mgmtDialogVisible" :title="`管理密钥（AK/SK） · #${mgmtDialogTarget?.index ?? ''} ${mgmtDialogTarget?.keyPrefix || ''}`" width="460px" append-to-body>
      <el-alert v-if="mgmtDialogTarget?.hasManagementKey" type="warning" :closable="false" show-icon title="该上游账号已配置管理密钥，保存后将覆盖；两栏全空保存则取消。" class="mgmt-dialog-alert" />
      <el-form label-position="top" @submit.prevent="saveManagementKeyPair">
        <el-form-item label="Access Key（访问密钥 ID）"><el-input v-model="mgmtAccessKeyInput" placeholder="AK，例如 AKTPxxxxxxxx" autocomplete="off" /></el-form-item>
        <el-form-item label="Secret Key（访问密钥）"><el-input v-model="mgmtSecretKeyInput" type="password" show-password placeholder="SK" autocomplete="new-password" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="mgmtDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="mgmtSaving" @click="saveManagementKeyPair">保存</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="secretDialogVisible" :title="`完整密钥 · ${secretDialogTitle}`" width="560px" append-to-body @closed="secretDialogValue = ''">
      <div class="secret-dialog-body">
        <div class="secret-dialog-value mono">{{ secretDialogValue }}</div>
        <el-button type="primary" :icon="Copy" @click="copySecretDialog">复制</el-button>
      </div>
      <template #footer>
        <el-button @click="secretDialogVisible = false">关闭</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="revealDialogVisible" title="邮箱验证 · 查看密钥明文" width="460px" append-to-body @closed="revealCode = ''">
      <el-alert type="info" :closable="false" show-icon class="reveal-alert" :title="revealAlertText" />
      <el-form label-position="top" @submit.prevent="verifyRevealCode">
        <el-form-item label="验证码">
          <div class="reveal-code-row">
            <el-input v-model="revealCode" placeholder="6 位验证码" maxlength="6" autocomplete="one-time-code" @keyup.enter="verifyRevealCode" />
            <el-button :loading="sendingCode" :disabled="!revealStatus?.emailReady || codeCountdown > 0" @click="sendRevealCode">{{ codeCountdown > 0 ? `${codeCountdown}s 后重发` : '发送验证码' }}</el-button>
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="revealDialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="verifyingCode" @click="verifyRevealCode">验证并查看</el-button>
      </template>
    </el-dialog>
    <el-dialog v-model="addDialogVisible" title="添加上游密钥" width="min(560px, 94vw)" append-to-body>
      <el-radio-group v-if="loginSupported" v-model="addMode" style="margin-bottom: 16px">
        <el-radio-button value="login">平台登录</el-radio-button>
        <el-radio-button value="manual">{{ codexChannel ? '手动填写 access token' : '手动填写 API Key' }}</el-radio-button>
      </el-radio-group>
      <template v-if="addMode === 'manual'">
        <el-input v-model="credentialValue" type="password" show-password autocomplete="new-password" :placeholder="codexChannel ? '填写 Codex 账号 access token（非 sk API Key）' : '填写上游 API Key'" @keyup.enter="addCredential" />
        <p v-if="codexChannel">手动填写的 access token 过期后需重新填写；也可切换「平台登录」添加账号。</p>
        <el-input v-if="props.managementKeySupported" v-model="credentialManagementValue" type="password" show-password autocomplete="new-password" :placeholder="props.managementKeyPair ? '管理密钥（可选，格式 AK:SK）' : '管理密钥（可选）'" style="margin-top: 12px" />
        <el-input v-model="credentialRemark" type="textarea" :rows="2" maxlength="500" show-word-limit aria-label="新密钥备注" placeholder="备注（可选，最多 500 字符）" style="margin-top: 12px" />
      </template>
      <el-alert v-else type="info" :closable="false" title="通过平台官方登录添加密钥。完成登录后，凭据会自动保存到当前渠道，可在密钥行中添加备注。" />
      <template #footer>
        <el-button :disabled="adding" @click="addDialogVisible = false">取消</el-button>
        <el-button v-if="addMode === 'manual'" type="primary" :loading="adding" :disabled="!credentialValue.trim()" @click="addCredential">添加密钥</el-button>
        <el-button v-else type="primary" :icon="LogIn" :loading="loginStarting" @click="beginCredentialLogin">打开平台登录页</el-button>
      </template>
    </el-dialog>
    <ChannelLoginDialog
      v-model="loginDialogVisible" :session="loginSession" :error="loginError" :elapsed="loginElapsed"
      :expires-in="loginExpiresIn" :starting="loginStarting"
      :relogin-account="reloginTarget && `账号 #${reloginTarget.index}`" @restart="beginCredentialLogin"
    />

  </el-drawer>
</template>

<style scoped>
/* 错误文案限制两行，完整内容放进 tooltip，避免把单行撑成十几行高的窄条。 */
.clamp-lines { display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; line-height: 1.45; }
/* 五列必须放得下，图标按钮压到 28px，配合 168px 的「操作」列不换行。 */
.row-actions .icon-button { width: 28px; height: 28px; }
.row-actions .icon-button.expired-relogin { border-color: #f3b5b5; background: #fef2f2; color: #c53030; }
.row-actions .icon-button.expired-relogin:hover { border-color: #e57373; background: #fee2e2; }
.credential-toolbar { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 14px; }.credential-add { display: flex; min-width: 0; flex: 1; flex-wrap: wrap; gap: 8px; }.mgmt-badge { display: inline-flex; align-items: center; justify-content: center; margin-left: 2px; padding: 0 5px; border: 1px solid #b8d4ea; border-radius: 4px; color: #2a6f9e; background: #eef6fc; font-size: 10px; line-height: 16px; }.cost-summary-grid { display: flex; flex-wrap: wrap; gap: 8px; margin-bottom: 14px; }.summary-item { display: flex; align-items: center; gap: 9px; padding: 7px 10px; border: 1px solid #dce2e7; border-radius: 6px; background: #fff; font-size: 11px; }.summary-item strong { color: #15202b; font-family: 'JetBrains Mono', monospace; }.cost-state { display: flex; min-width: 0; flex-direction: column; gap: 2px; font-size: 11px; }.cost-state small, .credential-status small { color: #7b8792; }.credential-status { display: flex; min-width: 0; flex-direction: column; gap: 2px; }.key-prefix { display: inline-flex; align-items: center; gap: 6px; }.reveal-alert { margin-bottom: 12px; }.reveal-code-row { display: flex; width: 100%; gap: 8px; }.reveal-code-row .el-input { flex: 1; }.secret-dialog-body { display: flex; flex-direction: column; gap: 12px; }.secret-dialog-value { padding: 10px 12px; border: 1px solid #d5dde3; border-radius: 6px; background: #f4f6f8; color: #15202b; font-size: 13px; line-height: 1.5; word-break: break-all; white-space: pre-wrap; }.cred-index { display: inline-flex; align-items: center; padding: 0 4px; border: 1px solid #d5dde3; border-radius: 4px; color: #5b6a77; background: #f4f6f8; font-size: 10px; line-height: 16px; cursor: help; }.key-prefix .cred-index + svg { margin-left: -2px; }.mgmt-dialog-alert { margin-bottom: 12px; }.row-actions { display: inline-flex; align-items: center; gap: 4px; }.credential-empty { display: flex; min-height: 170px; align-items: center; justify-content: center; gap: 8px; color: #7b8792; font-size: 12px; }.shared-balance { display: flex; align-items: center; gap: 8px; margin-top: 14px; padding: 10px; border: 1px solid #c6dae9; border-radius: 6px; color: #40505f; background: #f4f9fd; font-size: 12px; }
</style>

<style>
/* el-tooltip 挂在 body 上，scoped 样式够不到，这里给自动禁用/接口失败的长文案限宽。 */
.el-popper.credential-detail-popper { max-width: 320px; line-height: 1.5; white-space: normal; }
</style>
