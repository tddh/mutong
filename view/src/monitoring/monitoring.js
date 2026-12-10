import '../utils/vue-compiler.js'
import { createApp, ref, computed, onMounted } from 'vue'
import { useTheme } from '../composables/useTheme.js'
import { NavBar } from '../components/SharedComponents.js'
import { useAuth } from '../stores/auth.js'
import { API } from '../utils/api.js'
import '../styles/common.css'
import './monitoring.css'

/* 监控页 = Grafana 看板页内内嵌（docs/TODO.md「前端菜单收敛与监控重建」落地）。
   旧版自绘资源选择器 + pageSize=5000 全量扫 Nebula 的请求整体删除。
   Grafana 默认 X-Frame-Options: deny 禁 iframe；mutong 反代在 ModifyResponse
   剥掉该头（同源内嵌，准入仍 mutong 登录把门），无需改 Grafana 配置。
   看板列表由服务端代拉；免二次登录：反代统一注入配置凭据 Basic Auth，
   浏览器不见 Grafana 登录页；另保留新窗口打开。 */
const DASH_KEY = 'mutong.monitoring.dash'

createApp({
  components: { NavBar },
  setup() {
    const auth = useAuth()
    const { isDark } = useTheme()
    const boards = ref([])
    const currentUid = ref('')
    const loading = ref(true)
    const loadError = ref(null)
    const reloadKey = ref(0)

    const current = computed(() => boards.value.find((b) => b.uid === currentUid.value) || null)
    /* 页内 iframe 同源地址：kiosk 去 Grafana 自有外壳，theme 跟随 mutong；
       reloadKey 变更强制 iframe 重载（刷新按钮）。反代已剥 X-Frame-Options，可内嵌。 */
    const src = computed(() => {
      if (!current.value) return ''
      const q = new URLSearchParams({ kiosk: '', theme: isDark.value ? 'dark' : 'light', _r: String(reloadKey.value) })
      return `/grafana/d/${encodeURIComponent(current.value.uid)}?${q.toString()}`
    })

    const pick = (uid) => {
      currentUid.value = uid
      try {
        localStorage.setItem(DASH_KEY, uid)
      } catch {
        /* 隐私模式不持久，本页仍可切换 */
      }
    }
    const refreshFrame = () => {
      reloadKey.value += 1
    }
    const openExternal = () => {
      if (src.value) window.open(src.value, '_blank', 'noopener')
    }

    const loadBoards = async () => {
      try {
        const list = await API.grafana.dashboards()
        boards.value = Array.isArray(list) ? list : []
        let saved = null
        try {
          saved = localStorage.getItem(DASH_KEY)
        } catch {
          /* 忽略 */
        }
        const prefer = boards.value.find((b) => b.uid === saved) || boards.value.find((b) => b.uid === 'mutong-self') || boards.value[0]
        currentUid.value = prefer ? prefer.uid : ''
        if (boards.value.length === 0) loadError.value = 'Grafana 中没有可用看板'
      } catch (e) {
        loadError.value = `无法加载 Grafana 看板列表：${e?.message || e}。请确认后端已配置 server.grafanaURL 且 Grafana 可达。`
      } finally {
        loading.value = false
      }
    }

    onMounted(async () => {
      await auth.init()
      await loadBoards()
    })

    return { boards, currentUid, current, loading, loadError, src, pick, refreshFrame, openExternal }
  },
}).mount('#app')