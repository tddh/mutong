import './utils/vue-compiler.js'
import { createApp, ref, reactive, computed, onMounted } from 'vue'
import { NavBar } from './components/SharedComponents.js'
import { PageHeader, StatCard, Panel, MBtn, Skeleton, Icon } from './components/primitives.js'
import { SeverityDonut, HourlyBars, ClusterHealth, EventTimeline, SparkStatCard } from './components/charts.js'
import { toast } from './components/toast.js'
import { API } from './utils/api.js'
import { fetchOverviewStats } from './utils/stats.js'
import {
  withinWindow,
  aggregateSeverity,
  hourlyBuckets,
  dailyTrendValues,
  mergeEvents,
  fetchClusterRows,
} from './utils/dashboard.js'
import './styles/common.css'

const DAY_MS = 24 * 3600e3

/* 四个图表区各自三态（骨架/错误+重试/空态），互不拖累：
   任一数据源失败只让对应区进入错误态，不得静默画空图，更不得回退假数据。
   必须 reactive：setup 返回的 plain object 里的 ref 不会被模板解包，
   模板读 alertsSec.data 拿到的是 Ref 本体，.buckets 为 undefined 直接渲染崩溃。 */
function useAsyncSection(fn) {
  const sec = reactive({ loading: true, error: '', data: null })
  sec.load = async () => {
    sec.loading = true
    sec.error = ''
    try {
      sec.data = await fn()
    } catch (e) {
      sec.error = e.message || '未知错误'
    } finally {
      sec.loading = false
    }
  }
  return sec
}

createApp({
  // in-DOM 模板不分大小写，注册名必须是 kebab-case 对应的 PascalCase
  components: {
    NavBar,
    PageHeader,
    StatCard,
    MPanel: Panel,
    MBtn,
    MSkeleton: Skeleton,
    MIcon: Icon,
    SeverityDonut,
    HourlyBars,
    ClusterHealth,
    EventTimeline,
    SparkStatCard,
  },
  setup() {
    const stats = ref({
      resources: { total: 0, nodes: 0, pods: 0 },
      alerts: { active: 0, suppressed: 0 },
      inspection: { issues: 0 },
    })
    const loading = ref(true)
    const error = ref('')
    const updatedAt = ref('')
    const desc = computed(() => {
      if (loading.value) return '正在加载概览数据…'
      if (error.value) return '概览数据加载失败'
      return updatedAt.value ? `数据更新于 ${updatedAt.value}` : ''
    })

    const load = async () => {
      loading.value = true
      error.value = ''
      try {
        stats.value = await fetchOverviewStats()
        // 只有真实拿到数据才标注更新时间，失败时不得制造"数据新鲜"的假象
        updatedAt.value = new Date().toLocaleTimeString()
      } catch (e) {
        error.value = e.message || '未知错误'
        toast.error('概览数据加载失败: ' + error.value)
      } finally {
        loading.value = false
      }
    }

    // 告警：同一批近 24h 记录喂严重度环图、每小时柱状与活跃告警卡 sparkline
    const alertsSec = useAsyncSection(async () => {
      const res = await API.alerts.list({ status: 'all' })
      if (res && !Array.isArray(res.alerts)) throw new Error('告警接口返回数据缺失')
      const now = Date.now()
      const recent = withinWindow(res?.alerts, now)
      return {
        sev: aggregateSeverity(recent),
        buckets: hourlyBuckets(recent, now),
      }
    })

    // 巡检趋势：daily count 是唯一有历史存储的巡检序列，供巡检异常卡 sparkline
    const trendSec = useAsyncSection(async () => {
      const res = await API.inspection.trend(30)
      if (res && !Array.isArray(res.trend)) throw new Error('巡检趋势接口返回数据缺失')
      return dailyTrendValues(res?.trend)
    })

    const clustersSec = useAsyncSection(fetchClusterRows)

    // 事件流：executor.audit 走 soft 封装（失败已 toast），告警/巡检失败则整区报错
    const eventsSec = useAsyncSection(async () => {
      const now = Date.now()
      const [alertsRes, reportsRes, audits] = await Promise.all([
        API.alerts.list({ status: 'all' }),
        API.inspection.list({
          start: new Date(now - 7 * DAY_MS).toISOString(),
          end: new Date(now).toISOString(),
          limit: 20,
        }),
        API.executor.audit({}),
      ])
      if (alertsRes && !Array.isArray(alertsRes.alerts)) throw new Error('告警接口返回数据缺失')
      if (reportsRes && !Array.isArray(reportsRes.reports)) throw new Error('巡检历史接口返回数据缺失')
      const alerts = withinWindow(alertsRes?.alerts, now)
      return mergeEvents({ alerts, reports: reportsRes?.reports, audits }, 10)
    })

    const clusterCount = computed(() =>
      clustersSec.data ? clustersSec.data.length : null,
    )

    const loadAll = () => {
      load()
      alertsSec.load()
      trendSec.load()
      clustersSec.load()
      eventsSec.load()
    }

    onMounted(loadAll)

    return {
      stats,
      loading,
      error,
      desc,
      load,
      loadAll,
      alertsSec,
      trendSec,
      clustersSec,
      eventsSec,
      clusterCount,
    }
  },
}).mount('#app')