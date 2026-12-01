<script setup>
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import {
  Activity, ArrowUpRight, Check, ChevronDown, CircleHelp, Clock3, Copy,
  Gauge, Globe2, KeyRound, LayoutDashboard, LoaderCircle, LogOut, Mail,
  Menu, Plus, RefreshCw, Send, Server, Settings2, ShieldCheck, Trash2, X,
} from '@lucide/vue'

const navigation = [
  { key: 'overview', label: '概览', icon: LayoutDashboard },
  { key: 'channels', label: '渠道管理', icon: Server },
  { key: 'credentials', label: '凭证管理', icon: KeyRound },
  { key: 'logs', label: '发送日志', icon: Activity },
  { key: 'settings', label: '系统设置', icon: Settings2 },
]
const locale = zhCn

const activePage = ref('overview')
const auth = ref(null)
const currentUser = ref(null)
const loading = ref(false)
const pageLoading = ref(false)
const errorMessage = ref('')
const mobileMenuOpen = ref(false)
const dashboard = ref(null)
const channels = ref([])
const credentials = ref([])
const logs = ref({ items: [], page: 1, page_size: 20, total: 0 })
const settings = ref({})
const channelDialogOpen = ref(false)
const credentialDialogOpen = ref(false)
const editingChannelID = ref(0)
const editingCredentialID = ref(0)
const saving = ref(false)

const authForm = reactive({ username: '', password: '' })
const channelForm = reactive({
  name: '', host: '', port: 587, encryption: 'starttls', username: '', password: '',
  daily_limit: 0, weight: 10, priority: 100, sender_allowlist: '', enabled: true,
})
const credentialForm = reactive({
  name: '', username: '', password: '', sender_allowlist: '', daily_limit: 0, enabled: true,
})

const pageTitle = computed(() => navigation.find((item) => item.key === activePage.value)?.label ?? '概览')
const chartMaximum = computed(() => Math.max(1, ...(dashboard.value?.trend ?? []).map((item) => item.total)))

function notifyError(error) {
  errorMessage.value = error?.message || '请求失败，请稍后重试。'
}

async function request(path, options = {}) {
  const response = await fetch(path, {
    credentials: 'include',
    ...options,
    headers: { 'Content-Type': 'application/json', ...options.headers },
  })
  if (response.status === 204) return null
  const data = await response.json().catch(() => ({}))
  if (!response.ok) throw new Error(data.error || `请求失败（${response.status}）`)
  return data
}

async function loadAuth() {
  try {
    auth.value = await request('/api/auth/status')
    currentUser.value = auth.value.user ?? null
    if (auth.value.authenticated) await loadPage()
  } catch (error) {
    notifyError(error)
  }
}

async function authenticate() {
  loading.value = true
  errorMessage.value = ''
  try {
    const path = auth.value?.setup_required ? '/api/setup' : '/api/auth/login'
    const result = await request(path, { method: 'POST', body: JSON.stringify(authForm) })
    currentUser.value = result.user
    auth.value = { ...auth.value, setup_required: false, authenticated: true }
    authForm.password = ''
    await loadPage()
  } catch (error) {
    notifyError(error)
  } finally {
    loading.value = false
  }
}

async function logout() {
  try { await request('/api/auth/logout', { method: 'POST' }) } catch { /* Session cookie is cleared by the browser. */ }
  currentUser.value = null
  auth.value = { ...auth.value, authenticated: false }
  activePage.value = 'overview'
}

async function loadPage() {
  pageLoading.value = true
  errorMessage.value = ''
  try {
    if (activePage.value === 'overview') dashboard.value = await request('/api/dashboard')
    if (activePage.value === 'channels') channels.value = await request('/api/channels')
    if (activePage.value === 'credentials') credentials.value = await request('/api/credentials')
    if (activePage.value === 'logs') logs.value = await request(`/api/logs?page=${logs.value.page || 1}&page_size=20`)
    if (activePage.value === 'settings') settings.value = await request('/api/settings')
  } catch (error) {
    notifyError(error)
  } finally {
    pageLoading.value = false
  }
}

async function navigate(page) {
  activePage.value = page
  mobileMenuOpen.value = false
  await loadPage()
}

function resetChannelForm() {
  Object.assign(channelForm, {
    name: '', host: '', port: 587, encryption: 'starttls', username: '', password: '',
    daily_limit: 0, weight: 10, priority: 100, sender_allowlist: '', enabled: true,
  })
  editingChannelID.value = 0
}

function editChannel(channel) {
  Object.assign(channelForm, {
    name: channel.name, host: channel.host, port: channel.port, encryption: channel.encryption,
    username: channel.username, password: '', daily_limit: channel.daily_limit,
    weight: channel.weight, priority: channel.priority, sender_allowlist: channel.sender_allowlist,
    enabled: channel.enabled,
  })
  editingChannelID.value = channel.id
  channelDialogOpen.value = true
}

async function saveChannel() {
  saving.value = true
  errorMessage.value = ''
  try {
    const method = editingChannelID.value ? 'PUT' : 'POST'
    const path = editingChannelID.value ? `/api/channels/${editingChannelID.value}` : '/api/channels'
    await request(path, { method, body: JSON.stringify(channelForm) })
    channelDialogOpen.value = false
    await navigate('channels')
  } catch (error) {
    notifyError(error)
  } finally {
    saving.value = false
  }
}

async function testChannel(channel) {
  try {
    await request(`/api/channels/${channel.id}/test`, { method: 'POST' })
    ElMessage.success('连接与认证测试通过')
  } catch (error) {
    ElMessage.error(error.message)
  }
  await loadPage()
}

async function deleteChannel(channel) {
  try {
    await ElMessageBox.confirm(`删除渠道“${channel.name}”？`, '确认删除', { type: 'warning' })
    await request(`/api/channels/${channel.id}`, { method: 'DELETE' })
    await loadPage()
  } catch (error) {
    if (error !== 'cancel' && error !== 'close') notifyError(error)
  }
}

function resetCredentialForm() {
  Object.assign(credentialForm, { name: '', username: '', password: '', sender_allowlist: '', daily_limit: 0, enabled: true })
  editingCredentialID.value = 0
}

function editCredential(credential) {
  Object.assign(credentialForm, {
    name: credential.name, username: credential.username, password: '',
    sender_allowlist: credential.sender_allowlist, daily_limit: credential.daily_limit, enabled: credential.enabled,
  })
  editingCredentialID.value = credential.id
  credentialDialogOpen.value = true
}

async function saveCredential() {
  saving.value = true
  errorMessage.value = ''
  try {
    const method = editingCredentialID.value ? 'PUT' : 'POST'
    const path = editingCredentialID.value ? `/api/credentials/${editingCredentialID.value}` : '/api/credentials'
    await request(path, { method, body: JSON.stringify(credentialForm) })
    credentialDialogOpen.value = false
    await navigate('credentials')
  } catch (error) {
    notifyError(error)
  } finally {
    saving.value = false
  }
}

async function deleteCredential(credential) {
  try {
    await ElMessageBox.confirm(`删除凭证“${credential.name}”？`, '确认删除', { type: 'warning' })
    await request(`/api/credentials/${credential.id}`, { method: 'DELETE' })
    await loadPage()
  } catch (error) {
    if (error !== 'cancel' && error !== 'close') notifyError(error)
  }
}

async function setRoutingStrategy(value) {
  try {
    settings.value = await request('/api/settings', { method: 'PUT', body: JSON.stringify({ routing_strategy: value }) })
  } catch (error) {
    notifyError(error)
  }
}

async function changeLogPage(page) {
  logs.value.page = page
  await loadPage()
}

function formatDate(value) {
  if (!value) return '—'
  return new Intl.DateTimeFormat('zh-CN', { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(value))
}

function formatNumber(value) {
  return new Intl.NumberFormat('zh-CN').format(value || 0)
}

function statusLabel(status) {
  return ({ sent: '已发送', failed: '失败', ambiguous: '状态未知' })[status] || status || '—'
}

onMounted(loadAuth)
</script>

<template>
  <el-config-provider :locale="locale">
  <div v-if="!auth" class="auth-screen"><div class="auth-loading"><LoaderCircle :size="22" class="spin" /> 正在连接 SMTP Gateway</div></div>

  <div v-else-if="!auth.authenticated && !currentUser" class="auth-screen">
    <div class="auth-panel">
      <div class="brand-lockup">
        <div class="brand-mark"><Mail :size="19" /></div>
        <div>
          <div class="brand-name">SMTP Gateway</div>
          <div class="brand-caption">轻量级邮件发送网关</div>
        </div>
      </div>
      <div class="auth-copy">
        <div class="eyebrow">{{ auth?.setup_required ? 'WELCOME' : 'CONTROL PANEL' }}</div>
        <h1>{{ auth?.setup_required ? '创建管理员账号' : '欢迎回来' }}</h1>
        <p>{{ auth?.setup_required ? '设置第一个管理员账号，开始配置你的 SMTP 网关。' : '登录后管理 SMTP 渠道、发送凭证和投递记录。' }}</p>
      </div>
      <el-form label-position="top" @submit.prevent="authenticate">
        <el-form-item label="管理员用户名">
          <el-input v-model="authForm.username" autocomplete="username" placeholder="输入用户名" size="large" />
        </el-form-item>
        <el-form-item label="密码">
          <el-input v-model="authForm.password" autocomplete="current-password" placeholder="至少 8 位" show-password size="large" @keyup.enter="authenticate" />
        </el-form-item>
        <el-alert v-if="errorMessage" :title="errorMessage" type="error" :closable="false" show-icon class="auth-alert" />
        <el-button type="primary" size="large" :loading="loading" class="auth-submit" @click="authenticate">
          {{ auth?.setup_required ? '创建账号并继续' : '登录管理后台' }}
        </el-button>
      </el-form>
      <div class="auth-foot"><ShieldCheck :size="14" /> 管理后台仅对已登录管理员开放</div>
    </div>
  </div>

  <div v-else class="shell">
    <aside class="sidebar" :class="{ 'sidebar-open': mobileMenuOpen }">
      <div class="brand-lockup sidebar-brand">
        <div class="brand-mark"><Mail :size="19" /></div>
        <div>
          <div class="brand-name">SMTP Gateway</div>
          <div class="brand-caption">SELF-HOSTED MAIL RELAY</div>
        </div>
      </div>
      <div class="workspace-label">工作区</div>
      <nav class="main-nav">
        <button v-for="item in navigation" :key="item.key" class="nav-item" :class="{ active: activePage === item.key }" @click="navigate(item.key)">
          <component :is="item.icon" :size="17" stroke-width="1.8" />
          <span>{{ item.label }}</span>
          <span v-if="item.key === 'channels' && channels.length" class="nav-count">{{ channels.length }}</span>
        </button>
      </nav>
      <div class="sidebar-bottom">
        <div class="service-status"><span class="status-dot"></span><span>服务运行中</span></div>
        <div class="user-card">
          <div class="user-avatar">{{ currentUser?.username?.slice(0, 1)?.toUpperCase() || 'A' }}</div>
          <div class="user-details"><strong>{{ currentUser?.username || '管理员' }}</strong><span>系统管理员</span></div>
          <el-dropdown trigger="click">
            <button class="icon-button user-menu" aria-label="用户菜单"><ChevronDown :size="16" /></button>
            <template #dropdown>
              <el-dropdown-menu><el-dropdown-item @click="logout"><LogOut :size="15" /> 退出登录</el-dropdown-item></el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>
      </div>
    </aside>
    <div v-if="mobileMenuOpen" class="sidebar-scrim" @click="mobileMenuOpen = false"></div>
    <main class="main-area">
      <header class="topbar">
        <div class="topbar-left">
          <button class="icon-button mobile-menu-button" aria-label="打开菜单" @click="mobileMenuOpen = !mobileMenuOpen"><Menu :size="19" /></button>
          <div class="breadcrumbs"><span>工作区</span><span class="crumb-separator">/</span><strong>{{ pageTitle }}</strong></div>
        </div>
        <div class="topbar-actions">
          <span class="live-indicator"><span class="status-dot"></span>系统正常</span>
          <el-tooltip content="SMTP 接入配置" placement="bottom">
            <button class="icon-button help-button" aria-label="查看 SMTP 接入配置" @click="navigate('settings')"><CircleHelp :size="17" /></button>
          </el-tooltip>
        </div>
      </header>
      <section class="content-area">
        <div v-if="errorMessage && auth?.authenticated" class="global-error"><el-alert :title="errorMessage" type="error" show-icon :closable="true" @close="errorMessage = ''" /></div>

        <template v-if="activePage === 'overview'">
          <div class="page-heading">
            <div><div class="eyebrow">OVERVIEW</div><h1>系统概览</h1><p>查看邮件投递情况与 SMTP 服务状态。</p></div>
            <el-button :icon="RefreshCw" plain @click="loadPage">刷新数据</el-button>
          </div>
          <div v-loading="pageLoading" class="page-body">
            <div class="stat-grid">
              <article class="stat-card"><div class="stat-top"><span>今日发送</span><span class="stat-icon blue"><Send :size="17" /></span></div><strong>{{ formatNumber(dashboard?.today_total) }}</strong><div class="stat-foot"><span class="muted">成功 {{ formatNumber(dashboard?.today_sent) }} 封</span><span class="stat-trend"><ArrowUpRight :size="13" /> {{ (dashboard?.today_success_rate || 0).toFixed(1) }}%</span></div></article>
              <article class="stat-card"><div class="stat-top"><span>发送成功率</span><span class="stat-icon green"><Check :size="17" /></span></div><strong>{{ (dashboard?.today_success_rate || 0).toFixed(1) }}<small>%</small></strong><div class="stat-foot"><span class="muted">今日已完成投递</span><span class="stat-trend green-text">实时统计</span></div></article>
              <article class="stat-card"><div class="stat-top"><span>可用渠道</span><span class="stat-icon violet"><Globe2 :size="17" /></span></div><strong>{{ dashboard?.channels_healthy || 0 }}<small class="stat-total">/ {{ dashboard?.channels_enabled || 0 }}</small></strong><div class="stat-foot"><span class="muted">已启用的上游渠道</span><button class="text-action" @click="navigate('channels')">管理渠道 <ArrowUpRight :size="13" /></button></div></article>
              <article class="stat-card"><div class="stat-top"><span>累计成功</span><span class="stat-icon amber"><Mail :size="17" /></span></div><strong>{{ formatNumber(dashboard?.all_sent) }}</strong><div class="stat-foot"><span class="muted">所有成功发送记录</span><span class="stat-trend green-text">投递成功</span></div></article>
            </div>
            <div class="dashboard-grid">
              <section class="panel trend-panel">
                <div class="panel-heading"><div><h2>最近七天发送趋势</h2><p>成功投递与总发送量</p></div><div class="chart-legend"><span><i class="legend-blue"></i>总发送</span><span><i class="legend-green"></i>成功</span></div></div>
                <div class="chart-area">
                  <div class="chart-y-axis"><span>{{ chartMaximum }}</span><span>{{ Math.ceil(chartMaximum / 2) }}</span><span>0</span></div>
                  <div class="chart-columns">
                    <div v-for="day in dashboard?.trend || []" :key="day.date" class="chart-column">
                      <div class="chart-bar-stack">
                        <div class="chart-bar total-bar" :style="{ height: `${Math.max(3, day.total / chartMaximum * 100)}%` }" :title="`总发送 ${day.total}`"></div>
                        <div class="chart-bar sent-bar" :style="{ height: `${Math.max(2, day.sent / chartMaximum * 100)}%` }" :title="`成功 ${day.sent}`"></div>
                      </div>
                      <span>{{ new Date(`${day.date}T00:00:00`).toLocaleDateString('zh-CN', { weekday: 'short' }) }}</span>
                    </div>
                  </div>
                </div>
              </section>
              <section class="panel connect-panel">
                <div class="panel-heading"><div><h2>SMTP 接入</h2><p>在网站邮件配置中使用以下参数</p></div><span class="connect-icon"><Server :size="17" /></span></div>
                <div class="connection-row"><span>服务器地址</span><code>{{ settings.smtp_domain || 'localhost' }}</code></div>
                <div class="connection-row"><span>端口</span><code>{{ settings.smtp_starttls_addr || ':2587' }} <b>STARTTLS</b></code></div>
                <div class="connection-row"><span>用户认证</span><code>SMTP AUTH</code></div>
                <div class="connect-note"><ShieldCheck :size="15" /> 请创建凭证并使用凭证中的用户名和密码。</div>
                <button class="panel-link" @click="navigate('credentials')">管理 SMTP 凭证 <ArrowUpRight :size="14" /></button>
              </section>
            </div>
            <section class="panel recent-panel">
              <div class="panel-heading"><div><h2>最近发送</h2><p>网关最近处理的邮件</p></div><button class="panel-link" @click="navigate('logs')">查看全部 <ArrowUpRight :size="14" /></button></div>
              <div v-if="!dashboard?.recent_logs?.length" class="empty-inline"><Mail :size="18" /> 暂无发送记录</div>
              <div v-else class="recent-list">
                <div v-for="entry in dashboard.recent_logs" :key="entry.id" class="recent-row">
                  <span class="recent-status" :class="entry.status"><Check v-if="entry.status === 'sent'" :size="14" /><X v-else :size="14" /></span>
                  <div class="recent-info"><strong>{{ entry.subject || '(无主题)' }}</strong><span>{{ entry.from_address }} → {{ entry.recipients_json }}</span></div>
                  <span class="recent-date">{{ formatDate(entry.created_at) }}</span>
                </div>
              </div>
            </section>
          </div>
        </template>

        <template v-else-if="activePage === 'channels'">
          <div class="page-heading">
            <div><div class="eyebrow">UPSTREAM SMTP</div><h1>渠道管理</h1><p>配置上游 SMTP 服务，网关会按策略选择可用渠道。</p></div>
            <el-button type="primary" :icon="Plus" @click="resetChannelForm(); channelDialogOpen = true">添加渠道</el-button>
          </div>
          <div v-loading="pageLoading" class="page-body">
            <div class="table-summary"><span><strong>{{ channels.length }}</strong> 个渠道</span><span class="summary-legend"><i class="status-dot"></i> 正常 <i class="status-dot offline-dot"></i> 异常</span></div>
            <section class="panel table-panel">
              <el-table :data="channels" style="width: 100%" empty-text="还没有 SMTP 渠道，添加第一个上游服务吧。">
                <el-table-column label="渠道名称" min-width="190"><template #default="scope"><div class="channel-name-cell"><span class="channel-icon"><Server :size="15" /></span><div><strong>{{ scope.row.name }}</strong><small>{{ scope.row.host }}:{{ scope.row.port }}</small></div></div></template></el-table-column>
                <el-table-column label="加密" width="105"><template #default="scope"><span class="secure-pill">{{ scope.row.encryption.toUpperCase() }}</span></template></el-table-column>
                <el-table-column label="今日额度" min-width="155"><template #default="scope"><div class="quota-cell"><span>{{ formatNumber(scope.row.today_sent) }} <span class="muted">/ {{ scope.row.daily_limit ? formatNumber(scope.row.daily_limit) : '不限' }}</span></span><div class="quota-track"><i :style="{ width: `${scope.row.daily_limit ? Math.min(100, scope.row.today_sent / scope.row.daily_limit * 100) : 0}%` }"></i></div></div></template></el-table-column>
                <el-table-column label="优先级 / 权重" width="130"><template #default="scope"><span class="priority-value">{{ scope.row.priority }} <i>·</i> {{ scope.row.weight }}</span></template></el-table-column>
                <el-table-column label="状态" width="105"><template #default="scope"><span class="state-label" :class="scope.row.status"><i></i>{{ scope.row.status === 'healthy' ? '正常' : scope.row.status === 'disabled' ? '已停用' : '异常' }}</span></template></el-table-column>
                <el-table-column label="操作" width="190" fixed="right"><template #default="scope"><div class="row-actions"><el-button text type="primary" @click="testChannel(scope.row)">测试</el-button><el-button text @click="editChannel(scope.row)">编辑</el-button><el-button text type="danger" @click="deleteChannel(scope.row)"><Trash2 :size="14" /></el-button></div></template></el-table-column>
              </el-table>
            </section>
            <div class="info-strip"><CircleHelp :size="16" /><span>优先级数字越小越先使用，同一优先级内按权重调度。达到每日额度后会自动尝试下一个渠道。</span></div>
          </div>
        </template>

        <template v-else-if="activePage === 'credentials'">
          <div class="page-heading">
            <div><div class="eyebrow">SMTP ACCESS</div><h1>凭证管理</h1><p>为接入网站或应用创建独立的 SMTP 登录账号。</p></div>
            <el-button type="primary" :icon="Plus" @click="resetCredentialForm(); credentialDialogOpen = true">创建凭证</el-button>
          </div>
          <div v-loading="pageLoading" class="page-body">
            <div class="credentials-grid">
              <article v-for="credential in credentials" :key="credential.id" class="credential-card">
                <div class="credential-card-top"><span class="credential-icon"><KeyRound :size="17" /></span><span class="state-label" :class="credential.enabled ? 'healthy' : 'disabled'"><i></i>{{ credential.enabled ? '已启用' : '已停用' }}</span></div>
                <h3>{{ credential.name }}</h3><div class="credential-username"><span>SMTP 用户名</span><code>{{ credential.username }}</code></div>
                <div class="credential-meta"><span>每日额度</span><strong>{{ credential.daily_limit ? `${formatNumber(credential.daily_limit)} 封` : '不限' }}</strong></div>
                <div class="credential-meta"><span>发件人授权</span><strong>{{ credential.sender_allowlist || '不限' }}</strong></div>
                <div class="credential-footer"><span>创建于 {{ formatDate(credential.created_at) }}</span><div><el-button text @click="editCredential(credential)">编辑</el-button><el-button text type="danger" @click="deleteCredential(credential)"><Trash2 :size="14" /></el-button></div></div>
              </article>
              <button class="credential-add-card" @click="resetCredentialForm(); credentialDialogOpen = true"><span><Plus :size="19" /></span><strong>创建 SMTP 凭证</strong><small>为新的应用或服务分配接入账号</small></button>
            </div>
            <section class="panel connection-guide"><div class="guide-icon"><Copy :size="17" /></div><div><h2>应用接入参数</h2><p>在应用的邮件服务配置中填写网关地址、SMTP 端口、凭证用户名和密码。</p><div class="guide-tags"><span>SMTP AUTH</span><span>STARTTLS</span><span>端口 {{ settings.smtp_starttls_addr || ':2587' }}</span></div></div></section>
          </div>
        </template>

        <template v-else-if="activePage === 'logs'">
          <div class="page-heading">
            <div><div class="eyebrow">DELIVERY ACTIVITY</div><h1>发送日志</h1><p>追踪邮件状态、上游渠道和失败原因。</p></div>
            <el-button :icon="RefreshCw" plain @click="loadPage">刷新日志</el-button>
          </div>
          <div v-loading="pageLoading" class="page-body">
            <div class="table-summary"><span>共 <strong>{{ formatNumber(logs.total) }}</strong> 条记录</span><span class="muted"><Clock3 :size="14" /> 按发送时间倒序排列</span></div>
            <section class="panel table-panel">
              <el-table :data="logs.items" style="width: 100%" empty-text="暂无邮件发送记录。">
                <el-table-column label="时间" min-width="170"><template #default="scope"><span class="date-cell">{{ formatDate(scope.row.created_at) }}</span></template></el-table-column>
                <el-table-column label="发件人" min-width="180"><template #default="scope"><code class="address-cell">{{ scope.row.from_address }}</code></template></el-table-column>
                <el-table-column label="收件人" min-width="220"><template #default="scope"><code class="address-cell">{{ scope.row.recipients_json }}</code></template></el-table-column>
                <el-table-column label="主题" min-width="170"><template #default="scope"><span class="subject-cell">{{ scope.row.subject || '(无主题)' }}</span></template></el-table-column>
                <el-table-column label="状态" width="115"><template #default="scope"><span class="state-label" :class="scope.row.status"><i></i>{{ statusLabel(scope.row.status) }}</span></template></el-table-column>
                <el-table-column label="大小" width="95"><template #default="scope">{{ (scope.row.message_size / 1024).toFixed(1) }} KB</template></el-table-column>
                <el-table-column label="错误原因" min-width="210" show-overflow-tooltip><template #default="scope"><span class="error-cell">{{ scope.row.error_message || '—' }}</span></template></el-table-column>
              </el-table>
              <div v-if="logs.total > logs.page_size" class="pagination-wrap"><el-pagination background layout="prev, pager, next" :page-size="logs.page_size" :current-page="logs.page" :total="logs.total" @current-change="changeLogPage" /></div>
            </section>
          </div>
        </template>

        <template v-else-if="activePage === 'settings'">
          <div class="page-heading">
            <div><div class="eyebrow">GATEWAY CONFIGURATION</div><h1>系统设置</h1><p>查看服务监听参数并调整邮件渠道调度方式。</p></div>
          </div>
          <div v-loading="pageLoading" class="page-body settings-layout">
            <section class="panel settings-panel">
              <div class="panel-heading"><div><h2>SMTP 服务</h2><p>监听端口与 TLS 证书由 Docker Compose 环境变量配置。</p></div><span class="settings-icon"><Server :size="17" /></span></div>
              <div class="settings-row"><div><strong>SMTP 服务器域名</strong><span>客户端连接时使用的服务器主机名</span></div><code>{{ settings.smtp_domain || 'localhost' }}</code></div>
              <div class="settings-row"><div><strong>普通 SMTP</strong><span>启用 STARTTLS 后进行身份验证</span></div><code>{{ settings.smtp_addr || ':2525' }}</code></div>
              <div class="settings-row"><div><strong>SMTP + STARTTLS</strong><span>建议网站和应用优先使用</span></div><code>{{ settings.smtp_starttls_addr || ':2587' }}</code></div>
              <div class="settings-row"><div><strong>隐式 TLS</strong><span>证书状态 {{ settings.tls_configured === 'true' ? '已配置' : '未配置' }}</span></div><code>{{ settings.smtp_tls_addr || ':2465' }}</code></div>
              <div class="settings-row"><div><strong>最大邮件大小</strong><span>单封邮件含附件的上限</span></div><code>{{ formatNumber(Number(settings.max_message_bytes || 0) / 1024 / 1024) }} MB</code></div>
              <div class="settings-row"><div><strong>单封收件人数</strong><span>每次 SMTP 提交的收件人上限</span></div><code>{{ settings.max_recipients || '100' }}</code></div>
              <div class="settings-row"><div><strong>当前版本</strong><span>镜像构建版本标识</span></div><code>{{ settings.application_version || 'dev' }}</code></div>
              <div class="settings-row"><div><strong>明文连接认证</strong><span>生产环境建议保持关闭</span></div><span class="config-badge" :class="settings.allow_insecure_auth === 'true' ? 'warning' : 'secure'">{{ settings.allow_insecure_auth === 'true' ? '已允许' : '仅限 TLS' }}</span></div>
            </section>
            <section class="panel settings-panel">
              <div class="panel-heading"><div><h2>渠道调度</h2><p>选择同一优先级上游渠道的分配方式。</p></div><span class="settings-icon"><Gauge :size="17" /></span></div>
              <el-radio-group :model-value="settings.routing_strategy || 'weighted'" class="strategy-options" @change="setRoutingStrategy">
                <el-radio value="weighted" border><div class="strategy-copy"><strong>按权重分配</strong><span>权重较高的渠道获得更多发送机会。</span></div></el-radio>
                <el-radio value="round_robin" border><div class="strategy-copy"><strong>轮询分配</strong><span>在同一优先级渠道间依次切换。</span></div></el-radio>
              </el-radio-group>
            </section>
            <section class="info-strip"><CircleHelp :size="16" /><span>更改端口和证书请编辑服务器上的 <code>.env</code> 文件，然后运行 <code>docker compose up -d</code> 应用配置。</span></section>
          </div>
        </template>
      </section>
    </main>

    <el-dialog v-model="channelDialogOpen" :title="editingChannelID ? '编辑 SMTP 渠道' : '添加 SMTP 渠道'" width="620px" destroy-on-close>
      <el-form :model="channelForm" label-position="top" class="dialog-form" @submit.prevent="saveChannel">
        <div class="form-grid">
          <el-form-item label="渠道名称" required><el-input v-model="channelForm.name" placeholder="例如：企业邮箱主通道" /></el-form-item>
          <el-form-item label="加密方式"><el-select v-model="channelForm.encryption"><el-option label="STARTTLS" value="starttls" /><el-option label="隐式 TLS / SSL" value="tls" /><el-option label="无加密" value="plain" /></el-select></el-form-item>
          <el-form-item label="SMTP 服务器" required><el-input v-model="channelForm.host" placeholder="smtp.example.com" /></el-form-item>
          <el-form-item label="端口" required><el-input-number v-model="channelForm.port" :min="1" :max="65535" controls-position="right" /></el-form-item>
          <el-form-item label="SMTP 用户名"><el-input v-model="channelForm.username" autocomplete="off" /></el-form-item>
          <el-form-item :label="editingChannelID ? 'SMTP 密码（留空保持不变）' : 'SMTP 密码 / 授权码'"><el-input v-model="channelForm.password" type="password" show-password autocomplete="new-password" /></el-form-item>
          <el-form-item label="每日发送额度"><el-input-number v-model="channelForm.daily_limit" :min="0" :max="10000000" controls-position="right" /><div class="field-hint">0 表示不限制</div></el-form-item>
          <el-form-item label="负载权重"><el-input-number v-model="channelForm.weight" :min="1" :max="1000" controls-position="right" /></el-form-item>
          <el-form-item label="优先级"><el-input-number v-model="channelForm.priority" :min="1" :max="10000" controls-position="right" /></el-form-item>
          <el-form-item label="启用渠道"><el-switch v-model="channelForm.enabled" /></el-form-item>
          <el-form-item label="授权发件人邮箱" class="form-full"><el-input v-model="channelForm.sender_allowlist" type="textarea" :rows="2" placeholder="留空表示不限制，可用逗号分隔多个地址或填写 *@example.com" /><div class="field-hint">仅允许授权的发件人使用此上游渠道。</div></el-form-item>
        </div>
      </el-form>
      <template #footer><el-button @click="channelDialogOpen = false">取消</el-button><el-button type="primary" :loading="saving" @click="saveChannel">保存渠道</el-button></template>
    </el-dialog>

    <el-dialog v-model="credentialDialogOpen" :title="editingCredentialID ? '编辑 SMTP 凭证' : '创建 SMTP 凭证'" width="560px" destroy-on-close>
      <el-form :model="credentialForm" label-position="top" class="dialog-form" @submit.prevent="saveCredential">
        <el-form-item label="凭证名称" required><el-input v-model="credentialForm.name" placeholder="例如：官网邮件服务" /></el-form-item>
        <el-form-item label="SMTP 用户名" required><el-input v-model="credentialForm.username" autocomplete="off" placeholder="供应用 SMTP 登录使用" /></el-form-item>
        <el-form-item :label="editingCredentialID ? '新密码（留空保持不变）' : 'SMTP 密码'" required><el-input v-model="credentialForm.password" type="password" show-password autocomplete="new-password" placeholder="至少 8 位" /></el-form-item>
        <div class="form-grid">
          <el-form-item label="每日发送额度"><el-input-number v-model="credentialForm.daily_limit" :min="0" :max="10000000" controls-position="right" /><div class="field-hint">0 表示不限制</div></el-form-item>
          <el-form-item label="启用凭证"><el-switch v-model="credentialForm.enabled" /></el-form-item>
        </div>
        <el-form-item label="授权发件人邮箱"><el-input v-model="credentialForm.sender_allowlist" type="textarea" :rows="2" placeholder="留空表示不限制，可用逗号分隔多个地址" /></el-form-item>
      </el-form>
      <template #footer><el-button @click="credentialDialogOpen = false">取消</el-button><el-button type="primary" :loading="saving" @click="saveCredential">保存凭证</el-button></template>
    </el-dialog>
  </div>
  </el-config-provider>
</template>
