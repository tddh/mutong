import '../utils/vue-compiler.js'
import { computed, onMounted, ref } from 'vue'
import { useAuth } from '../stores/auth.js'
import { useTheme } from '../composables/useTheme.js'
import { Icon } from './icons.js'
import { NAV_MORE, NAV_PRIMARY } from './nav.config.js'

/* 由 nav.config.js 驱动，链接不硬编码在模板里。
   B 风格改为左侧边栏：12 个入口分两组直显（主入口 + 次级），
   原「更多」下拉及其 hover 桥接、窄视口翻转测量整套删除——纵向空间足够，
   下拉那套开合状态机不再有存在理由。窄屏 ≤900px 由 CSS 退回顶部横栏，组件不感知。 */
export const NavBar = {
  name: 'NavBar',
  components: { Icon },
  template: `
    <nav class="navbar" :class="{ collapsed }">
      <div class="nav-head">
        <div v-show="!collapsed" class="nav-brand" @click="home">牧童 · 重明</div>
        <button class="nav-collapse" type="button" @click="toggleCollapsed"
                :title="collapsed ? '展开侧栏' : '收起侧栏'"
                :aria-label="collapsed ? '展开侧栏' : '收起侧栏'"
                :aria-expanded="String(!collapsed)">
          <Icon name="collapse" :size="18" :stroke="1.8" />
        </button>
      </div>
      <div class="nav-links">
        <a v-for="it in primary" :key="it.href" :href="it.href" :title="it.label" :class="{ active: isActive(it.href) }">
          <Icon :name="it.icon" :size="16" /><span v-show="!collapsed">{{ it.label }}</span>
        </a>
      </div>
      <div v-if="more.length" class="nav-links nav-more-group">
        <button class="nav-group-title nav-group-toggle" type="button" @click="toggleMore"
                :aria-expanded="String(!moreHidden)" aria-controls="nav-more-links"
                :title="moreCollapsed ? '展开更多' : '折叠更多'">
          <span>更多</span>
          <Icon name="chevron" :size="14" class="nav-group-chevron" :class="{ up: moreCollapsed }" />
        </button>
        <div v-show="!moreHidden" id="nav-more-links" class="nav-group-links">
          <a v-for="it in more" :key="it.href" :href="it.href" :title="it.label" :class="{ active: isActive(it.href) }">
            <Icon :name="it.icon" :size="16" /><span v-show="!collapsed">{{ it.label }}</span>
          </a>
        </div>
      </div>
      <div class="nav-actions">
        <button class="theme-toggle" type="button" @click="toggleTheme"
                :title="isDark ? '切换到浅色' : '切换到暗色'"
                :aria-label="isDark ? '切换到浅色' : '切换到暗色'">
          <Icon :name="isDark ? 'moon' : 'sun'" :size="18" :stroke="1.8" />
        </button>
        <a v-if="auth.isAuthenticated" href="#" :title="auth.user?.username || '登出'" @click.prevent="logout"><Icon name="close" :size="16" /><span v-show="!collapsed">{{ auth.user?.username || '登出' }}</span></a>
        <a v-else href="/view/login.html" title="登录"><Icon name="arrow" :size="16" /><span v-show="!collapsed">登录</span></a>
      </div>
    </nav>
  `,
  setup() {
    const auth = useAuth()
    const { isDark, toggleTheme } = useTheme()
    const currentPath = ref(typeof window === 'undefined' ? '' : window.location.pathname)
    const home = () => {
      window.location.href = '/view/index.html'
    }
    const isActive = (href) => currentPath.value === href
    const logout = () => {
      auth.logout()
    }
    /* 侧栏收起态持久化：全站多页独立挂载，localStorage 是唯一跨页共享通道。
       真源是 nav 的 collapsed class，与 useTheme 的 data-theme 模式同构。 */
    const COLLAPSE_KEY = 'mutong.nav.collapsed'
    const collapsed = ref(false)
    try {
      collapsed.value = localStorage.getItem(COLLAPSE_KEY) === '1'
    } catch {
      /* 隐私模式下 localStorage 抛错，退回展开态 */
    }
    const toggleCollapsed = () => {
      collapsed.value = !collapsed.value
      try {
        localStorage.setItem(COLLAPSE_KEY, collapsed.value ? '1' : '0')
      } catch {
        /* 不持久但本页仍可切换 */
      }
    }
    /* 「更多」组折叠态：与侧栏收起同构的 localStorage 持久化。
       组内当前页 active 时强制展开，避免收起后丢失当前位置提示。 */
    const MORE_KEY = 'mutong.nav.moreCollapsed'
    const moreCollapsed = ref(false)
    try {
      moreCollapsed.value = localStorage.getItem(MORE_KEY) === '1'
    } catch {
      /* 隐私模式退回展开态 */
    }
    const toggleMore = () => {
      moreCollapsed.value = !moreCollapsed.value
      try {
        localStorage.setItem(MORE_KEY, moreCollapsed.value ? '1' : '0')
      } catch {
        /* 不持久但本页仍可切换 */
      }
    }
    /* 渲染用折叠态：组内有当前页时强制展开（持久化偏好不变），
       避免用户停在组内页面却看不到 active 提示 */
    const moreHidden = computed(() => moreCollapsed.value && !NAV_MORE.some((i) => isActive(i.href)))

    onMounted(async () => {
      await auth.init()
    })

    return {
      home,
      isActive,
      auth,
      logout,
      isDark,
      toggleTheme,
      primary: NAV_PRIMARY,
      more: NAV_MORE,
      collapsed,
      toggleCollapsed,
      moreCollapsed,
      moreHidden,
      toggleMore,
    }
  },
}