import { useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { Logo } from '../components/Logo'
import { Button } from '../shared/ui/button'
import { Field } from '../shared/ui/label'
import { Input } from '../shared/ui/input'
import { api } from '../lib/api'

export default function Login() {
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
