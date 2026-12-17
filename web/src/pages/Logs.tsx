import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Download, Pause, Play, Trash2, WrapText } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { toast } from 'sonner'
import { Button } from '../shared/ui/button'
import { Card } from '../shared/ui/card'
import { Input } from '../shared/ui/input'
import { TopBar } from '../shared/TopBar'
import { Segmented } from '../components/Segmented'
import { api } from '../lib/api'
import { onError } from '../lib/notify'
import { cn } from '../shared/lib/cn'

type Level = 'debug' | 'info' | 'warning' | 'error'
type Source = 'all' | 'pgm' | 'xray'
interface Line {
  raw: string
  src: 'pgm' | 'xray'
  level: Level
  time: string
  text: string
}

const RANK: Record<Level, number> = { debug: 0, info: 1, warning: 2, error: 3 }
const LEVEL_CLASS: Record<Level, string> = {
  debug: 'text-muted',
  info: 'text-text',
  warning: 'text-warning',
  error: 'text-danger',
}
const XRAY_RE = /^(\d{4}\/\d\d\/\d\d )?(\d\d:\d\d:\d\d(?:\.\d+)?) \[(Debug|Info|Warning|Error)\] (.*)$/
const PGM_RE = /^(\d\d:\d\d:\d\d) \[pgm\] (.*)$/

function parse(raw: string): Line {
  let m = PGM_RE.exec(raw)
  if (m) {
    const text = m[2]
    const level: Level = /^错误|失败|无法|未通过/.test(text) ? 'error' : /警告|提示/.test(text) ? 'warning' : 'info'
    return { raw, src: 'pgm', level, time: m[1], text }
  }
  m = XRAY_RE.exec(raw)
  if (m) return { raw, src: 'xray', level: m[3].toLowerCase() as Level, time: m[2].slice(0, 8), text: m[4] }
  // 其他输出(启动横幅、崩溃堆栈等)按 Xray 的 info 处理,出现 panic/fatal 时标红
  const bad = /panic|fatal|Failed to start|failed/i.test(raw)
  return { raw, src: 'xray', level: bad ? 'error' : 'info', time: '', text: raw }
}

export default function Logs() {
  const qc = useQueryClient()
  const initial = useQuery({ queryKey: ['logs'], queryFn: () => api<{ lines: string[] }>('/api/logs?n=1500'), staleTime: 0, gcTime: 0 })
  const [raw, setRaw] = useState<string[]>([])
  const [paused, setPaused] = useState(false)
  const [follow, setFollow] = useState(true)
  const [wrap, setWrap] = useState(true)
  const [source, setSource] = useState<Source>('all')
  const [level, setLevel] = useState<Level>('info')
  const [q, setQ] = useState('')
  const box = useRef<HTMLDivElement>(null)
  const pending = useRef<string[]>([])

  useEffect(() => {
    if (initial.data) setRaw(initial.data.lines ?? [])
  }, [initial.data])

  // 实时推送先进缓冲,暂停时不丢,恢复后一并显示
  useEffect(() => {
    if (!initial.data) return
    const es = new EventSource('/api/logs/stream')
    es.onmessage = (ev) => {
      pending.current.push(JSON.parse(ev.data) as string)
    }
    const t = setInterval(() => {
      if (paused || pending.current.length === 0) return
      const add = pending.current
      pending.current = []
      setRaw((prev) => [...prev, ...add].slice(-3000))
    }, 300)
    return () => {
      es.close()
      clearInterval(t)
    }
  }, [initial.data, paused])

  const lines = useMemo(() => raw.map(parse), [raw])
  const shown = useMemo(() => {
    const needle = q.trim().toLowerCase()
    return lines.filter((l) => (source === 'all' || l.src === source) && RANK[l.level] >= RANK[level] && (!needle || l.raw.toLowerCase().includes(needle)))
  }, [lines, source, level, q])

  useEffect(() => {
    if (follow && box.current) box.current.scrollTop = box.current.scrollHeight
  }, [shown, follow])

  const clear = async () => {
    try {
      await api('/api/logs', { method: 'DELETE' })
      pending.current = []
      setRaw([])
      qc.removeQueries({ queryKey: ['logs'] })
    } catch (e) {
      onError(e as Error)
    }
  }
  const download = () => {
    const blob = new Blob([shown.map((l) => l.raw).join('\n') + '\n'], { type: 'text/plain;charset=utf-8' })
    const a = document.createElement('a')
    a.href = URL.createObjectURL(blob)
    a.download = `pgm-${new Date().toISOString().slice(0, 19).replace(/[:T]/g, '-')}.log`
    a.click()
    URL.revokeObjectURL(a.href)
    toast.success(`已导出 ${shown.length} 行`)
  }

  return (
    <div className="mx-auto flex min-h-0 w-full max-w-6xl flex-1 flex-col gap-3 p-4 md:p-6">
      <TopBar title="日志" desc="PGM 事件与 Xray 输出。Xray 日志级别在「设置 → 高级」中调整(默认 warning,排查问题时改为 info)。" />
      <div className="flex flex-wrap items-center gap-2">
        <Segmented
          size="sm"
          value={source}
          onChange={setSource}
          options={[
            ['all', '全部'],
            ['pgm', 'PGM'],
            ['xray', 'Xray'],
          ]}
        />
        <Segmented
          size="sm"
          value={level}
          onChange={setLevel}
          options={[
            ['debug', '全部级别'],
            ['info', 'Info+'],
            ['warning', '警告+'],
            ['error', '仅错误'],
          ]}
        />
        <Input className="h-8 w-48 md:w-64" placeholder="搜索…" value={q} onChange={(e) => setQ(e.target.value)} />
        <div className="ml-auto flex items-center gap-1.5">
          <span className="text-xs text-muted">
            {shown.length}/{lines.length} 行
          </span>
          <Button
            size="sm"
            variant={paused ? 'soft' : 'secondary'}
            tooltip={paused ? '继续接收新日志' : '暂停接收(新日志会缓存)'}
            onClick={() => setPaused((p) => !p)}
          >
            {paused ? <Play className="size-4" /> : <Pause className="size-4" />}
            {paused ? '继续' : '暂停'}
          </Button>
          <Button size="sm" variant={follow ? 'soft' : 'secondary'} onClick={() => setFollow((f) => !f)}>
            {follow ? '自动滚动' : '停止滚动'}
          </Button>
          <Button size="sm" variant={wrap ? 'soft' : 'secondary'} aria-label="自动换行" tooltip="自动换行" onClick={() => setWrap((w) => !w)}>
            <WrapText className="size-4" />
          </Button>
          <Button size="sm" aria-label="导出" tooltip="导出当前显示的日志" onClick={download} disabled={shown.length === 0}>
            <Download className="size-4" />
          </Button>
          <Button size="sm" aria-label="清空" tooltip="清空日志" onClick={clear}>
            <Trash2 className="size-4" />
          </Button>
        </div>
      </div>
      <Card className="min-h-[50vh] flex-1 overflow-hidden">
        <div ref={box} className="h-full overflow-auto p-3 font-mono text-xs leading-5" onWheel={() => setFollow(false)}>
          {shown.length === 0 ? (
            <p className="text-muted">{lines.length === 0 ? '暂无日志' : '没有符合筛选条件的日志'}</p>
          ) : (
            shown.map((l, i) => (
              <div key={i} className={cn(wrap ? 'whitespace-pre-wrap break-all' : 'whitespace-pre', 'flex gap-2', LEVEL_CLASS[l.level])}>
                <span className="w-[4.5rem] shrink-0 text-muted">{l.time}</span>
                <span className={cn('w-9 shrink-0 text-center text-[10px] uppercase leading-5', l.src === 'pgm' ? 'text-accent' : 'text-muted')}>
                  {l.src === 'pgm' ? 'PGM' : 'XRAY'}
                </span>
                <span className="min-w-0">{l.text}</span>
              </div>
            ))
          )}
        </div>
      </Card>
    </div>
  )
}
