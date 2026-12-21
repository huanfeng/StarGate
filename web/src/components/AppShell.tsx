import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Activity,
  BarChart3,
  Boxes,
  Cable,
  Check,
  CircleAlert,
  Gauge,
  LogOut,
  Menu,
  MonitorSmartphone,
  Route,
  ScrollText,
  Server,
  Settings,
  Undo2,
} from 'lucide-react'
import { toast } from 'sonner'
import { NavLink, Outlet, useLocation } from 'react-router-dom'
import { AccentPicker } from '../shared/AccentPicker'
import { MobileDrawer } from '../shared/MobileDrawer'
import { ThemeToggle } from '../shared/ThemeToggle'
import { TopBarContext } from '../shared/TopBar'
import { Button } from '../shared/ui/button'
import { cn } from '../shared/lib/cn'
import { useConfirm } from '../shared/ui/confirm'
import { api, type ChangesData, type MutateResp, type StatusData } from '../lib/api'
import { onError } from '../lib/notify'
import { Logo } from './Logo'

type NavEntry = { to: string; label: string; icon: typeof Gauge; end?: boolean; gatewayOnly?: boolean }
const navGroups: { title?: string; items: NavEntry[] }[] = [
  { items: [{ to: '/', label: '仪表盘', icon: Gauge, end: true }] },
  {
    title: '代理',
    items: [
      { to: '/nodes', label: '节点', icon: Server },
      { to: '/rules', label: '分流规则', icon: Route },
      { to: '/inbounds', label: '代理入站', icon: Cable },
      { to: '/devices', label: '访问控制', icon: MonitorSmartphone, gatewayOnly: true },
    ],
  },
  {
    title: '监控',
    items: [
      { to: '/connections', label: '连接', icon: Activity },
      { to: '/traffic', label: '流量', icon: BarChart3 },
      { to: '/logs', label: '日志', icon: ScrollText },
    ],
  },
  {
    title: '系统',
    items: [
      { to: '/components', label: '组件更新', icon: Boxes },
      { to: '/settings', label: '设置', icon: Settings },
    ],
  },
]

function Sidebar({ username, onNavigate }: { username: string; onNavigate?: () => void }) {
  const { confirm: ask, confirmNode } = useConfirm()
  const status = useQuery({ queryKey: ['status'], queryFn: () => api<StatusData>('/api/status') })
  const client = status.data?.run_mode === 'client'
  // 桌面客户端没有账号,不显示账号/退出登录
  const info = useQuery({ queryKey: ['auth-info'], queryFn: () => api<{ desktop: boolean }>('/api/auth/info'), staleTime: Infinity })
  const desktop = !!info.data?.desktop
  const logout = useMutation({
    mutationFn: () => api('/api/auth/logout', { method: 'POST' }),
    // 整页刷新回到登录页,同时清掉所有缓存的数据
    onSettled: () => window.location.replace('/'),
  })
  const onLogout = async () => {
    if (await ask({ title: '退出登录', body: '确定退出当前账号吗?代理会继续运行。', confirmLabel: '退出' })) logout.mutate()
  }
  return (
    <div className="flex h-full flex-col">
      <div className="px-3 pb-4 pt-1">
        <Logo />
      </div>
      <nav className="grid gap-1">
        {navGroups.map((g, gi) => {
          const items = g.items.filter((i) => !(client && i.gatewayOnly))
          if (items.length === 0) return null
          return (
            <div key={gi} className="grid gap-1">
              {g.title && <div className="px-3 pb-1 pt-4 text-xs font-medium text-muted">{g.title}</div>}
              {items.map((i) => (
                <NavLink
                  key={i.to}
                  to={i.to}
                  end={i.end}
                  onClick={onNavigate}
                  className={({ isActive }) =>
                    cn(
                      'flex items-center gap-3 rounded-xl px-3 py-2 text-sm font-medium transition-colors',
                      isActive ? 'bg-accent-soft text-accent' : 'text-muted hover:bg-surface-hover hover:text-text',
                    )
                  }
                >
                  <i.icon className="size-[18px]" />
                  {i.label}
                </NavLink>
              ))}
            </div>
          )
        })}
      </nav>
      {!desktop && (
        <div className="mt-auto flex items-center justify-between gap-2 rounded-xl border border-border bg-surface-2 px-3 py-2">
          <span className="truncate text-sm">{username}</span>
          <Button variant="ghost" size="icon" aria-label="退出登录" tooltip="退出登录" loading={logout.isPending} onClick={onLogout}>
            <LogOut className="size-4" />
          </Button>
        </div>
      )}
      {confirmNode}
    </div>
  )
}

/** 配置已保存但尚未应用到运行中的代理时,顶部显示提示条 */
function PendingBar() {
  const qc = useQueryClient()
  const { confirm: ask, confirmNode } = useConfirm()
  const changes = useQuery({ queryKey: ['changes'], queryFn: () => api<ChangesData>('/api/changes'), refetchInterval: 10000 })
  const done = () => {
    qc.invalidateQueries()
  }
  const apply = useMutation({
    mutationFn: () => api<MutateResp>('/api/apply', { method: 'POST' }),
    onSuccess: () => toast.success('配置已应用'),
    onError,
    onSettled: done,
  })
  const revert = useMutation({
    mutationFn: () => api('/api/revert', { method: 'POST' }),
    onSuccess: () => toast.success('已撤销未应用的更改'),
    onError,
    onSettled: done,
  })
  const c = changes.data
  if (!c?.pending) return null
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2 border-b border-warning/30 bg-warning-soft px-3 py-2 text-sm sm:px-4 md:px-6">
      <CircleAlert className="size-4 shrink-0 text-warning" />
      <span className="min-w-0 flex-1">
        有尚未应用的更改{c.sections.length > 0 && <span className="text-muted">({c.sections.join('、')})</span>},当前仍按原配置运行。
      </span>
      <div className="flex shrink-0 gap-2">
        <Button
          size="sm"
          variant="ghost"
          disabled={apply.isPending}
          loading={revert.isPending}
          onClick={async () => {
            if (await ask({ title: '撤销更改', body: '把配置恢复为正在运行的版本?新导入的节点和测速结果会保留。', confirmLabel: '撤销', danger: true }))
              revert.mutate()
          }}
        >
          <Undo2 className="size-4" /> 撤销
        </Button>
        <Button size="sm" variant="primary" loading={apply.isPending} disabled={revert.isPending} onClick={() => apply.mutate()}>
          <Check className="size-4" /> 应用
        </Button>
      </div>
      {confirmNode}
    </div>
  )
}

export function AppShell({ username }: { username: string }) {
  const location = useLocation()
  const [titleEl, setTitleEl] = useState<HTMLElement | null>(null)
  const [actionsEl, setActionsEl] = useState<HTMLElement | null>(null)
  const [drawer, setDrawer] = useState(false)
  useEffect(() => setDrawer(false), [location.pathname])
  return (
    <TopBarContext.Provider value={{ title: titleEl, actions: actionsEl }}>
      <div className="flex h-dvh">
        <aside className="theme-fade hidden w-60 shrink-0 border-r border-border bg-surface px-3 py-4 md:block">
          <Sidebar username={username} />
        </aside>
        <div className="flex min-w-0 flex-1 flex-col">
          <header className="glass theme-fade flex h-14 shrink-0 items-center justify-between gap-2 border-b border-border px-2 sm:px-4 md:px-6">
            <div className="flex shrink-0 items-center gap-1 md:hidden">
              <Button variant="ghost" size="icon" aria-label="打开菜单" onClick={() => setDrawer(true)}>
                <Menu className="size-5" />
              </Button>
            </div>
            <div ref={setTitleEl} className="min-w-[5rem] flex-1 max-md:truncate md:min-w-0" />
            <div className="flex min-w-0 shrink items-center gap-1">
              <div ref={setActionsEl} className="flex min-w-0 shrink items-center gap-2" />
              <div className="hidden items-center gap-1 md:flex">
                <AccentPicker />
                <ThemeToggle />
              </div>
            </div>
          </header>
          <PendingBar />
          <main className="flex min-h-0 flex-1 flex-col overflow-y-auto">
            <Outlet />
          </main>
        </div>
        <MobileDrawer open={drawer} onOpenChange={setDrawer}>
          <Sidebar username={username} onNavigate={() => setDrawer(false)} />
          <div className="mt-2 flex items-center justify-between rounded-xl px-1">
            <span className="px-2 text-xs text-muted">外观</span>
            <div className="flex items-center gap-1">
              <AccentPicker />
              <ThemeToggle />
            </div>
          </div>
        </MobileDrawer>
      </div>
    </TopBarContext.Provider>
  )
}
