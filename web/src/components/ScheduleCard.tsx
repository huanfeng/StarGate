import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CalendarClock, CheckCircle2, Play, XCircle } from 'lucide-react'
import { useEffect, useState } from 'react'
import { toast } from 'sonner'
import { Button } from '../shared/ui/button'
import { Card } from '../shared/ui/card'
import { Input } from '../shared/ui/input'
import { Select } from '../shared/ui/select'
import { Switch } from '../shared/ui/switch'
import { api, type Schedule, type ScheduleView } from '../lib/api'
import { onError } from '../lib/notify'

const WEEKDAYS = ['周日', '周一', '周二', '周三', '周四', '周五', '周六']

export function useSchedules() {
  return useQuery({
    queryKey: ['schedules'],
    queryFn: () => api<ScheduleView[]>('/api/schedules'),
    refetchInterval: (q) => (q.state.data?.some((x) => x.running) ? 2000 : 30000),
  })
}

function describe(s: Schedule) {
  if (s.kind === 'interval') return `每 ${s.hours ?? 0} 小时`
  if (s.kind === 'weekly') return `每${WEEKDAYS[s.weekday ?? 0]} ${s.at}`
  return `每天 ${s.at}`
}

/** 定时任务设置:周期、启用、立即运行、上次结果 */
export function ScheduleCard({ name, hint }: { name: ScheduleView['name']; hint?: string }) {
  const qc = useQueryClient()
  const list = useSchedules()
  const v = list.data?.find((x) => x.name === name)
  const [f, setF] = useState<Schedule | null>(null)
  useEffect(() => {
    if (v) setF({ hours: 12, at: '04:00', weekday: 0, ...v.schedule })
  }, [v?.schedule.enabled, v?.schedule.kind, v?.schedule.hours, v?.schedule.at, v?.schedule.weekday]) // eslint-disable-line react-hooks/exhaustive-deps
  const save = useMutation({
    mutationFn: (s: Schedule) => api(`/api/schedules/${name}`, { method: 'PUT', body: s }),
    onSuccess: (_r, s) => toast.success(s.enabled ? `已设为${describe(s)}自动运行` : '已关闭定时运行'),
    onError,
    onSettled: () => qc.invalidateQueries({ queryKey: ['schedules'] }),
  })
  const run = useMutation({
    mutationFn: () => api(`/api/schedules/${name}/run`, { method: 'POST' }),
    onSuccess: () => toast.message('已开始运行,完成后在此显示结果'),
    onError,
    onSettled: () => setTimeout(() => qc.invalidateQueries({ queryKey: ['schedules'] }), 800),
  })
  if (!v || !f) return null
  const set = (p: Partial<Schedule>) => setF({ ...f, ...p })
  const base = { hours: 12, at: '04:00', weekday: 0, ...v.schedule }
  const dirty = f.kind !== base.kind || f.hours !== base.hours || f.at !== base.at || f.weekday !== base.weekday
  return (
    <Card className="grid gap-3 p-4">
      <div className="flex items-center justify-between gap-3">
        <div className="min-w-0">
          <div className="flex items-center gap-2 text-sm font-semibold">
            <CalendarClock className="size-4 text-muted" />
            定时{v.label}
          </div>
          {hint && <p className="mt-0.5 text-xs text-muted">{hint}</p>}
        </div>
        <Switch
          checked={f.enabled}
          aria-label={`定时${v.label}`}
          onCheckedChange={(on) => {
            const next = { ...f, enabled: on }
            setF(next)
            save.mutate(next)
          }}
        />
      </div>
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <Select
          className="w-32"
          value={f.kind}
          onValueChange={(k) => set({ kind: k as Schedule['kind'] })}
          options={[
            { value: 'interval', label: '按间隔' },
            { value: 'daily', label: '每天' },
            { value: 'weekly', label: '每周' },
          ]}
        />
        {f.kind === 'interval' ? (
          <span className="flex items-center gap-2">
            每
            <Input
              className="w-20"
              type="number"
              min={1}
              max={720}
              value={f.hours ?? 12}
              onChange={(e) => set({ hours: Number(e.target.value) })}
              aria-label="间隔小时"
            />
            小时
          </span>
        ) : (
          <>
            {f.kind === 'weekly' && (
              <Select
                className="w-24"
                value={String(f.weekday ?? 0)}
                onValueChange={(d) => set({ weekday: Number(d) })}
                options={WEEKDAYS.map((w, i) => ({ value: String(i), label: w }))}
              />
            )}
            <Input className="w-28" type="time" value={f.at ?? '04:00'} onChange={(e) => set({ at: e.target.value })} aria-label="运行时间" />
          </>
        )}
        {dirty && (
          <Button size="sm" variant="primary" loading={save.isPending} onClick={() => save.mutate(f)}>
            保存
          </Button>
        )}
        <Button size="sm" variant="ghost" className="ml-auto" loading={run.isPending || v.running} onClick={() => run.mutate()}>
          <Play className="size-3.5" /> 立即运行
        </Button>
      </div>
      <div className="grid gap-0.5 text-xs text-muted">
        {v.state?.last_run ? (
          <span className="flex items-start gap-1.5">
            {v.state.ok ? <CheckCircle2 className="mt-0.5 size-3.5 shrink-0 text-success" /> : <XCircle className="mt-0.5 size-3.5 shrink-0 text-danger" />}
            <span className="break-all">
              上次 {new Date(v.state.last_run * 1000).toLocaleString()}:{v.state.message || (v.state.ok ? '完成' : '失败')}
            </span>
          </span>
        ) : (
          <span>尚未运行过</span>
        )}
        {v.schedule.enabled && v.next ? <span>下次运行:{new Date(v.next * 1000).toLocaleString()}</span> : null}
      </div>
    </Card>
  )
}
