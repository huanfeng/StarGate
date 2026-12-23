import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Activity, BarChart3, Boxes, Cable, Check, CircleAlert, Gauge, MonitorSmartphone, Route, ScrollText, Server, Settings, Undo2 } from 'lucide-react'
import { toast } from 'sonner'
import { AppShell as StarAppShell, Button, SidebarAccount, useConfirm } from '@star/ui'
import { api, type ChangesData, type MutateResp, type StatusData } from '../lib/api'
import { onError } from '../lib/notify'
import { Logo } from './Logo'
import { VersionBadge } from './VersionBadge'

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
  const status = useQuery({ queryKey: ['status'], queryFn: () => api<StatusData>('/api/status') })
  const client = status.data?.run_mode === 'client'
  // 桌面客户端没有账号,不显示账号/退出登录
  const info = useQuery({ queryKey: ['auth-info'], queryFn: () => api<{ desktop: boolean; version: string }>('/api/auth/info'), staleTime: Infinity })
  const logout = useMutation({
    mutationFn: () => api('/api/auth/logout', { method: 'POST' }),
    // 整页刷新回到登录页,同时清掉所有缓存的数据
    onSettled: () => window.location.replace('/'),
  })
  const nav = navGroups.map((g) => ({ title: g.title, items: g.items.filter((i) => !(client && i.gatewayOnly)) }))
  return (
    <StarAppShell
      brand={
        <div className="flex items-center gap-2">
          <Logo />
          {info.data?.version && <VersionBadge version={info.data.version} />}
        </div>
      }
      nav={nav}
      banner={<PendingBar />}
      sidebarFooter={
        info.data && !info.data.desktop ? (
          <SidebarAccount username={username} onLogout={() => logout.mutate()} pending={logout.isPending} confirmBody="确定退出当前账号吗?代理会继续运行。" />
        ) : undefined
      }
    />
  )
}
