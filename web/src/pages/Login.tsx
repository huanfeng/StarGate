import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { Logo } from '../components/Logo'
import { Button } from '../shared/ui/button'
import { Field } from '../shared/ui/label'
import { Input } from '../shared/ui/input'
import { api } from '../lib/api'

/** 桌面客户端没有账号密码:会话失效时提示从托盘重新进入 */
function DesktopExpired() {
  return (
    <div className="grid min-h-dvh place-items-center bg-bg p-4">
      <div className="w-full max-w-sm rounded-2xl border border-border bg-surface p-6 shadow-md">
        <Logo className="mb-6" />
        <h1 className="text-lg font-semibold">需要重新进入管理界面</h1>
        <p className="mt-2 text-sm text-muted">桌面客户端没有账号和密码,这个页面的授权已失效(例如服务重启过,或授权已过期)。</p>
        <p className="mt-3 text-sm">
          请在任务栏右下角找到 PGM 图标,<b>双击图标</b>,或右键选择「<b>打开管理界面</b>」,会自动授权并打开新页面。
        </p>
        <p className="mt-3 text-xs text-muted">找不到图标时,点任务栏的「显示隐藏的图标」小箭头展开。</p>
      </div>
    </div>
  )
}

export default function Login() {
  const info = useQuery({ queryKey: ['auth-info'], queryFn: () => api<{ desktop: boolean }>('/api/auth/info'), staleTime: Infinity })
  if (info.data?.desktop) return <DesktopExpired />
  return <LoginForm />
}

function LoginForm() {
  const qc = useQueryClient()
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function submit(e: FormEvent) {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await api('/api/auth/login', { method: 'POST', body: { username, password } })
      await qc.invalidateQueries({ queryKey: ['me'] })
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="grid min-h-dvh place-items-center bg-bg p-4">
      {/* 标准的 username/password 字段 + autocomplete,浏览器的密码管理器可以记住账号密码 */}
      <form onSubmit={submit} className="w-full max-w-sm rounded-2xl border border-border bg-surface p-6 shadow-md" method="post">
        <Logo className="mb-6" />
        <div className="grid gap-4">
          <Field label="用户名">
            <Input name="username" autoComplete="username" autoFocus value={username} onChange={(e) => setUsername(e.target.value)} />
          </Field>
          <Field label="密码" error={error}>
            <Input name="password" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} />
          </Field>
          <Button type="submit" variant="primary" size="lg" loading={busy} disabled={!username || !password}>
            登录
          </Button>
        </div>
        <p className="mt-4 text-xs text-muted">首次启动的初始密码会打印在服务日志中(journalctl -u pgm)。</p>
      </form>
    </div>
  )
}
