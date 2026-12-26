<script setup lang="ts">
import { computed, onMounted } from 'vue'
import { Activity, ArrowUpRight, Coins, KeyRound, Network, ShieldCheck } from '@lucide/vue'
import HomeQuickstartCard from '../components/HomeQuickstartCard.vue'
import HomeRoutingShowcase from '../components/HomeRoutingShowcase.vue'
import RichContent from '../components/RichContent.vue'
import SiteFooter from '../components/SiteFooter.vue'
import { useSystemStore } from '../stores/system'

const system = useSystemStore()

const gatewayBaseUrl = computed(() => {
  const configured = system.information.serverUrl.trim()
  if (configured) return configured.replace(/\/+$/, '')
  if (typeof window !== 'undefined' && window.location?.origin) return window.location.origin
  return 'https://your-gateway.example.com'
})

const hasCustomHomeContent = computed(() => Boolean(system.information.homeContent.trim()))

function resetLogo(event: Event) {
  ;(event.target as HTMLImageElement).src = '/aiferry-logo.png'
}

onMounted(() => {
  void system.load().catch(() => undefined)
})
</script>

<template>
  <main class="home-page">
    <header class="home-header">
      <div class="home-header-inner">
        <RouterLink class="home-brand" to="/" :aria-label="system.systemName">
          <span class="home-brand-mark">
            <img :src="system.logoUrl" alt="" @error="resetLogo" />
          </span>
          <span class="home-brand-text">
            <strong>{{ system.systemName }}</strong>
            <small>统一模型网关</small>
          </span>
        </RouterLink>

        <nav class="home-nav" aria-label="主导航">
          <a href="#capabilities">核心能力</a>
          <a href="#quickstart">接入方式</a>
          <a v-if="hasCustomHomeContent" href="#announcements">站点说明</a>
          <RouterLink class="home-login" :to="{ name: 'login', query: { returnTo: '/dashboard' } }">
            进入控制台
          </RouterLink>
        </nav>
      </div>
    </header>

    <section class="home-hero" aria-labelledby="home-title">
      <div class="hero-copy">
        <div class="hero-status">
          <span class="status-dot" aria-hidden="true" />
          <span>多渠道调度与协议互通</span>
          <span v-if="system.version" class="mono status-version">v{{ system.version }}</span>
        </div>

        <h1 id="home-title">
          把分散的模型渠道，<br />收束成一条稳定航线。
        </h1>

        <p class="hero-lede">
          {{ system.systemName }} 统一接管多上游渠道、账号密钥、协议转换与精细计费。业务端只需配置一次地址，把路由择优、故障切换与成本观测留在网关内部持续演进。
        </p>

        <div class="hero-actions">
          <RouterLink class="action-primary" :to="{ name: 'login', query: { returnTo: '/dashboard' } }">
            <span>进入控制台</span>
            <ArrowUpRight :size="17" aria-hidden="true" />
          </RouterLink>
          <a class="action-secondary" href="#quickstart">查看接入示例</a>
        </div>

        <dl class="hero-pillars" aria-label="核心特性">
          <div>
            <dt>多协议互通</dt>
            <dd>支持 Chat、Responses 与 Messages 端点</dd>
          </div>
          <div>
            <dt>组合级容错</dt>
            <dd>按模型与密钥独立评分冷却，异常自动接管</dd>
          </div>
          <div>
            <dt>全链路计费</dt>
            <dd>按公开模型统一费率，区分输入与缓存命中</dd>
          </div>
        </dl>
      </div>

      <figure class="hero-visual hero-visual-frame">
        <img
          src="/home-hero-harbor.webp"
          alt="AiFerry 多渠道光路汇聚与分流示意图"
          class="hero-visual-image"
          width="1536"
          height="1024"
          fetchpriority="high"
        />
        <figcaption class="hero-visual-strip">
          <div class="strip-endpoint">
            <span class="strip-dot" aria-hidden="true" />
            <code class="mono">{{ gatewayBaseUrl }}/v1</code>
          </div>
          <div class="strip-tags">
            <span>会话粘性</span>
            <span>故障转移</span>
            <span>缓存保真</span>
          </div>
        </figcaption>
      </figure>
    </section>

    <section id="capabilities" class="home-section" aria-labelledby="capabilities-title">
      <div class="section-head">
        <h2 id="capabilities-title">不只做转发，把上游的复杂留在网关里。</h2>
        <p>面向团队与多项目并行的工程级调度能力，让每一次模型调用都可预期、可追溯、可止损。</p>
      </div>

      <div class="bento-grid">
        <article class="bento-card bento-wide">
          <div class="card-head">
            <span class="card-icon icon-cobalt"><Network :size="20" aria-hidden="true" /></span>
            <div>
              <h3>跨协议自动桥接与稳态路由</h3>
              <p>同一公开模型可挂载多家上游渠道，按优先级与权重调度；连续对话自动保持会话亲和，流式工具调用与思考内容无损透传。</p>
            </div>
          </div>
          <HomeRoutingShowcase />
        </article>

        <article class="bento-card bento-compact">
          <span class="card-icon icon-teal"><KeyRound :size="20" aria-hidden="true" /></span>
          <h3>多密钥隔离与健康评分</h3>
          <p>同一渠道下的多把账号密钥独立统计健康分。单把密钥遭遇 401 失效或 429 限流时自动避让冷却，立即切换同渠道其余健康账号，不连坐整条渠道。</p>
          <ul class="card-facts">
            <li>支持渠道分组与访问密钥细粒度授权</li>
            <li>按「模型 × 密钥」维度独立记录冷却窗口</li>
            <li>支持 Casdoor 统一认证与角色权限隔离</li>
          </ul>
        </article>

        <article class="bento-card bento-compact">
          <span class="card-icon icon-cobalt"><Coins :size="20" aria-hidden="true" /></span>
          <h3>按公开模型维护统一价格</h3>
          <p>模型定价与渠道解耦，渠道只作为同步与供给来源。精确核算输入、输出与缓存命中 token，按密钥、用户与模型维度实时汇总成本。</p>
          <ul class="card-facts">
            <li>精准识别上游缓存命中字段，避免漏计</li>
            <li>支持余额、兑换码与多币种展示口径</li>
            <li>内置渠道额度与积分余额自动巡检同步</li>
          </ul>
        </article>

        <article class="bento-card bento-wide bento-observability">
          <div class="card-head">
            <span class="card-icon icon-teal"><Activity :size="20" aria-hidden="true" /></span>
            <div>
              <h3>全链路可观测与响应质量守卫</h3>
              <p>每笔请求的候选尝试轨迹、首字延迟、流式截断与失败原因完整记录；配合敏感信息脱敏还原与计划任务巡检，排障不必再猜黑盒。</p>
            </div>
          </div>

          <div class="telemetry-grid" aria-label="可观测维度">
            <div class="telemetry-item">
              <span class="mono telemetry-k">调用轨迹</span>
              <strong>逐跳记录候选切换与延迟</strong>
              <p>清晰还原备用地址、同渠道换密钥与跨渠道兜底的每一次真实上游尝试。</p>
            </div>
            <div class="telemetry-item">
              <span class="mono telemetry-k">报文留痕</span>
              <strong>收发报文按配额异步落盘</strong>
              <p>不阻塞转发主链路，异常 4xx / 协议错配场景可随时回看脱敏请求与响应体。</p>
            </div>
            <div class="telemetry-item">
              <span class="mono telemetry-k">质量守卫</span>
              <strong>识别空回包与协议标记泄漏</strong>
              <p>在向客户端提交字节前拦下上游坏响应，交由候选链重试或切换健康节点。</p>
            </div>
          </div>
        </article>
      </div>
    </section>

    <section id="quickstart" class="home-dark-band" aria-labelledby="quickstart-title">
      <div class="dark-band-inner">
        <div class="dark-band-copy">
          <h2 id="quickstart-title">
            只改一行地址，<br />现有代码立刻接入。
          </h2>
          <p>
            保持你熟悉的 OpenAI 或 Anthropic 官方 SDK，只需把请求地址指向 {{ system.systemName }} 并换上签发的访问密钥，即可透明获得多渠道容错、协议转换与用量审计。
          </p>

          <div class="dark-visual-wrap">
            <img
              src="/home-architecture-visual.webp"
              alt="AiFerry 深海光路容错路由结构图"
              class="dark-visual-image"
              width="1344"
              height="756"
            />
          </div>
        </div>

        <div class="dark-band-code">
          <HomeQuickstartCard :base-url="gatewayBaseUrl" />

          <div class="security-note">
            <ShieldCheck :size="18" aria-hidden="true" />
            <p>支持请求敏感凭据脱敏与响应还原、客户端密钥限流配额，以及多节点集群协同部署。</p>
          </div>
        </div>
      </div>
    </section>

    <section v-if="hasCustomHomeContent" id="announcements" class="home-custom-section" aria-label="站点说明">
      <div class="home-custom-card">
        <RichContent :value="system.information.homeContent" />
      </div>
    </section>

    <section class="home-cta" aria-labelledby="home-cta-title">
      <div class="home-cta-inner">
        <div>
          <h2 id="home-cta-title">准备好整理你的模型渠道了吗？</h2>
          <p>登录 {{ system.systemName }} 控制台，配置上游渠道、签发访问密钥并查看实时调用观测。</p>
        </div>
        <RouterLink class="action-primary" :to="{ name: 'login', query: { returnTo: '/dashboard' } }">
          <span>登录控制台</span>
          <ArrowUpRight :size="17" aria-hidden="true" />
        </RouterLink>
      </div>
    </section>

    <SiteFooter class="home-footer" />
  </main>
</template>

<style scoped>
.home-page {
  --home-bg: #f7fafc;
  --home-surface: #ffffff;
  --home-ink: #0b192c;
  --home-muted: #52657a;
  --home-line: #dde6f0;
  --home-cobalt: #0066e6;
  --home-cobalt-hover: #0052bc;
  --home-teal: #009975;
  --home-abyss: #091728;

  min-height: 100vh;
  color: var(--home-ink);
  background:
    radial-gradient(920px 540px at 82% -6%, rgb(0 102 230 / 8%), transparent 68%),
    radial-gradient(720px 440px at 8% 12%, rgb(0 153 117 / 6%), transparent 65%),
    var(--home-bg);
}

.home-header {
  position: sticky;
  top: 0;
  z-index: 30;
  border-bottom: 1px solid rgb(221 230 240 / 82%);
  background: rgb(247 250 252 / 86%);
  backdrop-filter: blur(14px);
}

.home-header-inner,
.home-hero,
.home-section,
.dark-band-inner,
.home-custom-section,
.home-cta-inner {
  width: min(1220px, calc(100% - 48px));
  margin: 0 auto;
}

.home-header-inner {
  display: flex;
  min-height: 70px;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
}

.home-brand {
  display: inline-flex;
  align-items: center;
  gap: 11px;
  color: inherit;
  text-decoration: none;
}

.home-brand-mark {
  display: grid;
  width: 38px;
  height: 38px;
  place-items: center;
  overflow: hidden;
  border: 1px solid #cfe0f2;
  border-radius: 10px;
  background: #ffffff;
  box-shadow: 0 2px 8px rgb(11 25 44 / 6%);
}

.home-brand-mark img {
  width: 28px;
  height: 28px;
  object-fit: contain;
}

.home-brand-text {
  display: grid;
  line-height: 1.15;
}

.home-brand-text strong {
  font-size: 17px;
  font-weight: 700;
  letter-spacing: -0.01em;
}

.home-brand-text small {
  margin-top: 2px;
  color: var(--home-muted);
  font-size: 11px;
}

.home-nav {
  display: flex;
  align-items: center;
  gap: 26px;
}

.home-nav > a:not(.home-login) {
  color: var(--home-muted);
  font-size: 14px;
  font-weight: 520;
  text-decoration: none;
  transition: color 150ms ease;
}

.home-nav > a:not(.home-login):hover {
  color: var(--home-cobalt);
}

.home-login {
  display: inline-flex;
  align-items: center;
  padding: 9px 16px;
  border: 1px solid #c9d9eb;
  border-radius: 9px;
  color: var(--home-ink);
  background: #ffffff;
  font-size: 13px;
  font-weight: 620;
  text-decoration: none;
  transition: border-color 150ms ease, color 150ms ease, box-shadow 150ms ease;
}

.home-login:hover {
  border-color: var(--home-cobalt);
  color: var(--home-cobalt);
  box-shadow: 0 4px 12px rgb(0 102 230 / 10%);
}

.home-hero {
  display: grid;
  grid-template-columns: minmax(0, 0.96fr) minmax(0, 1.04fr);
  align-items: center;
  gap: clamp(32px, 5vw, 72px);
  padding: clamp(48px, 6.5vw, 84px) 0 clamp(56px, 6.5vw, 88px);
}

.hero-status {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 6px 12px;
  border: 1px solid #cfe0f2;
  border-radius: 999px;
  color: #174c8c;
  background: rgb(255 255 255 / 90%);
  font-size: 12px;
  font-weight: 560;
}

.status-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--home-teal);
  box-shadow: 0 0 0 3px rgb(0 153 117 / 18%);
}

.status-version {
  padding-left: 8px;
  border-left: 1px solid #d5e2f0;
  color: var(--home-muted);
  font-size: 11px;
}

.hero-copy h1 {
  margin: 20px 0 0;
  color: var(--home-ink);
  font-size: clamp(34px, 3.7vw, 50px);
  font-weight: 760;
  line-height: 1.18;
  letter-spacing: -0.025em;
  text-wrap: balance;
}

.hero-lede {
  max-width: 530px;
  margin: 22px 0 0;
  color: var(--home-muted);
  font-size: 16px;
  line-height: 1.78;
}

.hero-actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 14px;
  margin-top: 32px;
}

.action-primary,
.action-secondary {
  display: inline-flex;
  min-height: 46px;
  align-items: center;
  justify-content: center;
  gap: 8px;
  padding: 0 22px;
  border-radius: 10px;
  font-size: 14px;
  font-weight: 620;
  text-decoration: none;
  transition: background 150ms ease, border-color 150ms ease, color 150ms ease, box-shadow 150ms ease;
}

.action-primary {
  color: #ffffff;
  background: var(--home-cobalt);
  box-shadow: 0 10px 24px rgb(0 102 230 / 22%);
}

.action-primary:hover {
  background: var(--home-cobalt-hover);
  box-shadow: 0 12px 28px rgb(0 102 230 / 28%);
}

.action-secondary {
  border: 1px solid #cbd9e8;
  color: var(--home-ink);
  background: #ffffff;
}

.action-secondary:hover {
  border-color: #93b8e6;
  color: var(--home-cobalt);
}

.action-primary:focus-visible,
.action-secondary:focus-visible,
.home-login:focus-visible,
.home-brand:focus-visible,
.home-nav a:focus-visible {
  outline: 2px solid var(--home-cobalt);
  outline-offset: 2px;
}

.hero-pillars {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 18px;
  margin: 42px 0 0;
  padding-top: 26px;
  border-top: 1px solid var(--home-line);
}

.hero-pillars dt {
  color: var(--home-ink);
  font-size: 13px;
  font-weight: 680;
}

.hero-pillars dd {
  margin: 6px 0 0;
  color: var(--home-muted);
  font-size: 12.5px;
  line-height: 1.6;
}

.hero-visual {
  margin: 0;
}

.hero-visual-frame {
  overflow: hidden;
  border: 1px solid #d5e2f0;
  border-radius: 20px;
  background: #ffffff;
  box-shadow: 0 28px 64px rgb(11 25 44 / 10%), 0 2px 6px rgb(11 25 44 / 4%);
}

.hero-visual-image {
  display: block;
  width: 100%;
  height: auto;
  aspect-ratio: 3 / 2;
  object-fit: cover;
  background: #eef4fa;
}

.hero-visual-strip {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 13px 18px;
  border-top: 1px solid #e4ecf5;
  background: #fbfdff;
}

.strip-endpoint {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}

.strip-endpoint code {
  overflow: hidden;
  color: #164b8a;
  font-size: 12px;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.strip-dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--home-teal);
  flex-shrink: 0;
}

.strip-tags {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.strip-tags span {
  padding: 3px 9px;
  border: 1px solid #dce6f2;
  border-radius: 999px;
  color: #465b70;
  background: #ffffff;
  font-size: 11px;
  font-weight: 540;
}

.home-section {
  padding: 28px 0 88px;
}

.section-head {
  max-width: 700px;
  margin-bottom: 34px;
}

.section-head h2 {
  margin: 0;
  color: var(--home-ink);
  font-size: clamp(26px, 3vw, 38px);
  font-weight: 720;
  line-height: 1.2;
  letter-spacing: -0.02em;
}

.section-head p {
  margin: 12px 0 0;
  color: var(--home-muted);
  font-size: 15px;
  line-height: 1.75;
}

.bento-grid {
  display: grid;
  grid-template-columns: repeat(12, minmax(0, 1fr));
  gap: 18px;
}

.bento-card {
  display: flex;
  flex-direction: column;
  padding: 26px;
  border: 1px solid var(--home-line);
  border-radius: 16px;
  background: var(--home-surface);
  box-shadow: 0 6px 20px rgb(11 25 44 / 4%);
}

.bento-wide {
  grid-column: span 7;
}

.bento-compact {
  grid-column: span 5;
}

.card-head {
  display: flex;
  align-items: flex-start;
  gap: 14px;
}

.card-icon {
  display: grid;
  width: 42px;
  height: 42px;
  flex: 0 0 42px;
  place-items: center;
  border-radius: 11px;
}

.icon-cobalt {
  color: var(--home-cobalt);
  background: #edf5ff;
  border: 1px solid #cde0f7;
}

.icon-teal {
  color: var(--home-teal);
  background: #e8f7f2;
  border: 1px solid #bce8da;
}

.bento-card h3 {
  margin: 0;
  color: var(--home-ink);
  font-size: 18px;
  font-weight: 680;
  line-height: 1.3;
}

.bento-compact h3 {
  margin-top: 18px;
}

.bento-card p {
  margin: 8px 0 0;
  color: var(--home-muted);
  font-size: 14px;
  line-height: 1.72;
}

.card-facts {
  display: grid;
  gap: 10px;
  margin: 22px 0 0;
  padding: 18px 0 0;
  border-top: 1px solid #edf2f7;
  list-style: none;
}

.card-facts li {
  position: relative;
  padding-left: 16px;
  color: #31465c;
  font-size: 13px;
  line-height: 1.55;
}

.card-facts li::before {
  position: absolute;
  top: 7px;
  left: 0;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--home-teal);
  content: '';
}

.telemetry-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
  margin-top: 22px;
}

.telemetry-item {
  padding: 15px;
  border: 1px solid #e1eaf3;
  border-radius: 11px;
  background: #f8fbfe;
}

.telemetry-k {
  display: inline-block;
  color: var(--home-cobalt);
  font-size: 11px;
  font-weight: 600;
}

.telemetry-item strong {
  display: block;
  margin-top: 7px;
  color: var(--home-ink);
  font-size: 13.5px;
  line-height: 1.4;
}

.telemetry-item p {
  margin: 6px 0 0;
  font-size: 12.5px;
  line-height: 1.62;
}

.home-dark-band {
  padding: 84px 0;
  color: #f0f6fc;
  background:
    radial-gradient(640px 380px at 14% 12%, rgb(0 102 230 / 24%), transparent 68%),
    radial-gradient(560px 360px at 88% 82%, rgb(0 153 117 / 20%), transparent 68%),
    var(--home-abyss);
}

.dark-band-inner {
  display: grid;
  grid-template-columns: minmax(0, 0.92fr) minmax(0, 1.08fr);
  align-items: start;
  gap: clamp(32px, 5vw, 68px);
}

.dark-band-copy h2 {
  margin: 0;
  color: #ffffff;
  font-size: clamp(26px, 3vw, 38px);
  font-weight: 720;
  line-height: 1.2;
  letter-spacing: -0.02em;
}

.dark-band-copy p {
  margin: 16px 0 0;
  color: #a9bfd6;
  font-size: 15px;
  line-height: 1.78;
}

.dark-visual-wrap {
  margin-top: 28px;
  overflow: hidden;
  border: 1px solid rgb(148 184 224 / 20%);
  border-radius: 14px;
  background: #0c1d31;
}

.dark-visual-image {
  display: block;
  width: 100%;
  height: auto;
  aspect-ratio: 16 / 9;
  object-fit: cover;
}

.dark-band-code {
  display: grid;
  gap: 16px;
}

.security-note {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 14px 16px;
  border: 1px solid rgb(70 200 168 / 24%);
  border-radius: 11px;
  background: rgb(0 153 117 / 10%);
  color: #cde7e0;
}

.security-note svg {
  margin-top: 2px;
  color: #46c8a8;
  flex-shrink: 0;
}

.security-note p {
  margin: 0;
  font-size: 13px;
  line-height: 1.65;
}

.home-custom-section {
  padding-top: 56px;
}

.home-custom-card {
  padding: 28px 32px;
  border: 1px solid var(--home-line);
  border-radius: 16px;
  background: var(--home-surface);
}

.home-cta {
  padding: 64px 0;
}

.home-cta-inner {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
  padding: 36px 40px;
  border: 1px solid #cde0f4;
  border-radius: 18px;
  background: linear-gradient(135deg, #ffffff 0%, #eff6ff 58%, #eaf8f3 100%);
  box-shadow: 0 14px 36px rgb(11 25 44 / 6%);
}

.home-cta-inner h2 {
  margin: 0;
  color: var(--home-ink);
  font-size: clamp(22px, 2.4vw, 30px);
  font-weight: 700;
}

.home-cta-inner p {
  margin: 8px 0 0;
  color: var(--home-muted);
  font-size: 14.5px;
}

.home-footer {
  background: #ffffff;
}

@media (prefers-reduced-motion: reduce) {
  .action-primary,
  .action-secondary,
  .home-login,
  .home-nav a {
    transition: none;
  }
}

@media (max-width: 1024px) {
  .home-hero,
  .dark-band-inner {
    grid-template-columns: 1fr;
  }

  .bento-wide,
  .bento-compact {
    grid-column: span 12;
  }

  .telemetry-grid {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 680px) {
  .home-header-inner,
  .home-hero,
  .home-section,
  .dark-band-inner,
  .home-custom-section,
  .home-cta-inner {
    width: min(100% - 28px, 640px);
  }

  .home-nav {
    gap: 12px;
  }

  .home-nav > a:not(.home-login) {
    display: none;
  }

  .hero-pillars {
    grid-template-columns: 1fr;
    gap: 14px;
  }

  .bento-card {
    padding: 20px;
  }

  .home-cta-inner {
    padding: 26px 22px;
  }

  .home-dark-band {
    padding: 60px 0;
  }
}
</style>
