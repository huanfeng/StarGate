import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Fingerprint } from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { toast } from 'sonner'
import { Button } from '../../shared/ui/button'
import { Dialog } from '../../shared/ui/dialog'
import { Input } from '../../shared/ui/input'
import { Field } from '../../shared/ui/label'
import { Select } from '../../shared/ui/select'
import { api, type MutateResp, type NodeForm } from '../../lib/api'
import { notifySaved, onError } from '../../lib/notify'

const PROTOCOLS = [
  { value: 'vless', label: 'VLESS' },
  { value: 'vmess', label: 'VMess' },
  { value: 'trojan', label: 'Trojan' },
  { value: 'ss', label: 'Shadowsocks' },
  { value: 'hysteria2', label: 'Hysteria2' },
  { value: 'socks', label: 'SOCKS5' },
  { value: 'http', label: 'HTTP' },
]
const TRANSPORTS = [
  { value: 'tcp', label: 'TCP (RAW)' },
  { value: 'ws', label: 'WebSocket' },
  { value: 'grpc', label: 'gRPC' },
  { value: 'httpupgrade', label: 'HTTPUpgrade' },
  { value: 'xhttp', label: 'XHTTP' },
]
const SS_METHODS = [
  'aes-128-gcm',
  'aes-256-gcm',
  'chacha20-ietf-poly1305',
  'xchacha20-ietf-poly1305',
  '2022-blake3-aes-128-gcm',
  '2022-blake3-aes-256-gcm',
  '2022-blake3-chacha20-poly1305',
  'none',
].map((v) => ({ value: v, label: v }))
const FINGERPRINTS = ['', 'chrome', 'firefox', 'safari', 'edge', 'ios', 'android', 'random', 'randomized'].map((v) => ({
  value: v || '_',
  label: v || '默认',
}))

const empty: NodeForm = { name: '', protocol: 'vless', address: '', port: 443, params: { type: 'tcp', security: 'tls', encryption: 'none' } }

/** 新增(id 为空)或编辑节点 */
export function NodeFormDialog({ open, onOpenChange, id }: { open: boolean; onOpenChange: (v: boolean) => void; id?: string }) {
  const qc = useQueryClient()
  const existing = useQuery({ queryKey: ['node', id], queryFn: () => api<NodeForm>(`/api/nodes/${id}`), enabled: open && !!id, staleTime: 0 })
  const [f, setF] = useState<NodeForm>(empty)
  const [dirty, setDirty] = useState(false)
  useEffect(() => {
    if (!open) return
    setDirty(false)
    if (!id) setF({ ...empty, params: { ...empty.params } })
    else if (existing.data) setF({ ...existing.data, params: { ...existing.data.params } })
  }, [open, id, existing.data])

  const p = f.params
  const set = (patch: Partial<NodeForm>) => {
    setF((x) => ({ ...x, ...patch }))
    setDirty(true)
  }
  const param = (k: string, v: string) => {
    setF((x) => ({ ...x, params: { ...x.params, [k]: v } }))
    setDirty(true)
  }
  const proto = f.protocol
  const usesStream = proto !== 'hysteria2'
  const sec = proto === 'hysteria2' ? 'tls' : p.security || 'none'
  const tr = p.type || 'tcp'

  const save = useMutation({
    mutationFn: () => {
      const params = { ...f.params }
      if (proto === 'hysteria2') params.security = 'tls'
      if (params.fp === '_') delete params.fp
      return id
        ? api<MutateResp>(`/api/nodes/${id}`, { method: 'PUT', body: { ...f, params } })
        : api<MutateResp>('/api/nodes', { method: 'POST', body: { ...f, params } })
    },
    onSuccess: (r) => {
      notifySaved(r, id ? '节点已保存' : '节点已添加')
      onOpenChange(false)
    },
    onError,
    onSettled: () => {
      qc.invalidateQueries({ queryKey: ['nodes'] })
      qc.invalidateQueries({ queryKey: ['node', id] })
      qc.invalidateQueries({ queryKey: ['status'] })
    },
  })
  const pin = useMutation({
    mutationFn: () => api<{ pcs: string; subject: string; issuer: string; not_after: string }>(`/api/nodes/${id}/pin`, { method: 'POST' }),
    onSuccess: (r) => {
      param('pcs', r.pcs)
      toast.success(`已获取证书指纹(${r.subject},有效期至 ${new Date(r.not_after).toLocaleDateString()}),请核对后保存`)
    },
    onError,
  })

  const secOptions = useMemo(
    () =>
      proto === 'vless'
        ? [
            { value: 'none', label: '无' },
            { value: 'tls', label: 'TLS' },
            { value: 'reality', label: 'REALITY' },
          ]
        : [
            { value: 'none', label: '无' },
            { value: 'tls', label: 'TLS' },
          ],
    [proto],
  )

  const loading = !!id && existing.isLoading
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      title={id ? '编辑节点' : '添加节点'}
      description={f.subscription_id ? '这是订阅中的节点,下次更新订阅时修改会被覆盖。' : undefined}
      dirty={dirty}
      busy={save.isPending}
      className="max-w-2xl"
      footer={
        <Button variant="primary" loading={save.isPending} disabled={loading || !f.address.trim()} onClick={() => save.mutate()}>
          保存
        </Button>
      }
    >
      {loading ? (
        <p className="text-sm text-muted">加载中…</p>
      ) : (
        <div className="grid gap-4 md:grid-cols-2">
          <Field label="名称">
            <Input value={f.name} onChange={(e) => set({ name: e.target.value })} placeholder="可留空" />
          </Field>
          <Field label="协议" required>
            <Select
              value={proto}
              onValueChange={(v) => {
                const params: Record<string, string> = { ...p }
                if (v === 'trojan' && !params.security) params.security = 'tls'
                if (v === 'vless' && !params.encryption) params.encryption = 'none'
                if (v === 'ss' && !params.method) params.method = 'aes-256-gcm'
                if (v !== 'vless' && params.security === 'reality') params.security = 'tls'
                set({ protocol: v, params })
              }}
              options={PROTOCOLS}
            />
          </Field>
          <Field label="服务器地址" required>
            <Input value={f.address} onChange={(e) => set({ address: e.target.value })} placeholder="域名或 IP" autoComplete="off" />
          </Field>
          <Field label="端口" required>
            <Input type="number" min={1} max={65535} value={f.port} onChange={(e) => set({ port: Number(e.target.value) })} />
          </Field>

          {(proto === 'vless' || proto === 'vmess') && (
            <Field label="UUID" required className="md:col-span-2">
              <Input value={p.id ?? ''} onChange={(e) => param('id', e.target.value)} autoComplete="off" spellCheck={false} />
            </Field>
          )}
          {proto === 'vless' && (
            <>
              <Field label="流控 (flow)" hint="REALITY/TLS + TCP 常用 xtls-rprx-vision">
                <Select
                  value={p.flow || '_'}
                  onValueChange={(v) => param('flow', v === '_' ? '' : v)}
                  options={[
                    { value: '_', label: '无' },
                    { value: 'xtls-rprx-vision', label: 'xtls-rprx-vision' },
                  ]}
                />
              </Field>
              <Field label="加密 (encryption)" hint="通常为 none">
                <Input value={p.encryption ?? 'none'} onChange={(e) => param('encryption', e.target.value)} spellCheck={false} />
              </Field>
            </>
          )}
          {proto === 'vmess' && (
            <>
              <Field label="加密方式">
                <Select
                  value={p.scy || 'auto'}
                  onValueChange={(v) => param('scy', v)}
                  options={['auto', 'aes-128-gcm', 'chacha20-poly1305', 'none', 'zero'].map((v) => ({ value: v, label: v }))}
                />
              </Field>
              <Field label="alterId">
                <Input type="number" value={p.aid ?? '0'} onChange={(e) => param('aid', e.target.value)} />
              </Field>
            </>
          )}
          {proto === 'ss' && (
            <Field label="加密方式" required>
              <Select value={p.method || 'aes-256-gcm'} onValueChange={(v) => param('method', v)} options={SS_METHODS} />
            </Field>
          )}
          {(proto === 'socks' || proto === 'http') && (
            <Field label="用户名">
              <Input value={p.user ?? ''} onChange={(e) => param('user', e.target.value)} autoComplete="off" />
            </Field>
          )}
          {proto !== 'vless' && proto !== 'vmess' && (
            <Field label={proto === 'hysteria2' ? '认证密码' : '密码'} required={proto !== 'socks' && proto !== 'http'}>
              <Input value={p.password ?? ''} onChange={(e) => param('password', e.target.value)} autoComplete="off" spellCheck={false} />
            </Field>
          )}

          {usesStream && proto !== 'socks' && (
            <>
              <h3 className="mt-2 text-sm font-semibold md:col-span-2">传输</h3>
              <Field label="传输方式">
                <Select value={tr === 'splithttp' ? 'xhttp' : tr} onValueChange={(v) => param('type', v)} options={TRANSPORTS} />
              </Field>
              {tr === 'tcp' && (
                <Field label="伪装类型" hint="vmess 的 HTTP 伪装">
                  <Select
                    value={p.headerType || 'none'}
                    onValueChange={(v) => param('headerType', v === 'none' ? '' : v)}
                    options={[
                      { value: 'none', label: '无' },
                      { value: 'http', label: 'HTTP' },
                    ]}
                  />
                </Field>
              )}
              {(tr === 'ws' || tr === 'httpupgrade' || tr === 'xhttp' || tr === 'splithttp' || (tr === 'tcp' && p.headerType === 'http')) && (
                <>
                  <Field label="路径 (path)">
                    <Input value={p.path ?? ''} onChange={(e) => param('path', e.target.value)} placeholder="/" />
                  </Field>
                  <Field label="Host">
                    <Input value={p.host ?? ''} onChange={(e) => param('host', e.target.value)} />
                  </Field>
                </>
              )}
              {tr === 'grpc' && (
                <>
                  <Field label="serviceName">
                    <Input value={p.serviceName ?? ''} onChange={(e) => param('serviceName', e.target.value)} />
                  </Field>
                  <Field label="模式">
                    <Select
                      value={p.mode || 'gun'}
                      onValueChange={(v) => param('mode', v === 'gun' ? '' : v)}
                      options={[
                        { value: 'gun', label: 'gun' },
                        { value: 'multi', label: 'multi' },
                      ]}
                    />
                  </Field>
                </>
              )}
              {(tr === 'xhttp' || tr === 'splithttp') && (
                <Field label="XHTTP 模式">
                  <Select
                    value={p.mode || 'auto'}
                    onValueChange={(v) => param('mode', v === 'auto' ? '' : v)}
                    options={['auto', 'packet-up', 'stream-up', 'stream-one'].map((v) => ({ value: v, label: v }))}
                  />
                </Field>
              )}
            </>
          )}

          {proto !== 'socks' && (
            <>
              <h3 className="mt-2 text-sm font-semibold md:col-span-2">安全</h3>
              {proto !== 'hysteria2' && (
                <Field label="安全类型">
                  <Select value={sec} onValueChange={(v) => param('security', v)} options={secOptions} />
                </Field>
              )}
              {sec !== 'none' && (
                <Field label="SNI (serverName)" hint="留空则使用 Host 或服务器地址">
                  <Input value={p.sni ?? ''} onChange={(e) => param('sni', e.target.value)} />
                </Field>
              )}
              {(sec === 'tls' || sec === 'reality') && proto !== 'hysteria2' && (
                <Field label="uTLS 指纹 (fp)">
                  <Select value={p.fp || '_'} onValueChange={(v) => param('fp', v === '_' ? '' : v)} options={FINGERPRINTS} />
                </Field>
              )}
              {sec === 'tls' && (
                <Field label="ALPN" hint="逗号分隔,如 h2,http/1.1;通常留空">
                  <Input value={p.alpn ?? ''} onChange={(e) => param('alpn', e.target.value)} />
                </Field>
              )}
              {sec === 'reality' && (
                <>
                  <Field label="公钥 (pbk)" required className="md:col-span-2">
                    <Input value={p.pbk ?? ''} onChange={(e) => param('pbk', e.target.value)} spellCheck={false} />
                  </Field>
                  <Field label="shortId (sid)">
                    <Input value={p.sid ?? ''} onChange={(e) => param('sid', e.target.value)} spellCheck={false} />
                  </Field>
                  <Field label="spiderX (spx)">
                    <Input value={p.spx ?? ''} onChange={(e) => param('spx', e.target.value)} />
                  </Field>
                </>
              )}
              {proto === 'hysteria2' && (
                <>
                  <Field label="混淆">
                    <Select
                      value={p.obfs || 'none'}
                      onValueChange={(v) => param('obfs', v === 'none' ? '' : v)}
                      options={[
                        { value: 'none', label: '无' },
                        { value: 'salamander', label: 'salamander' },
                      ]}
                    />
                  </Field>
                  {p.obfs === 'salamander' && (
                    <Field label="混淆密码">
                      <Input value={p.obfsPassword ?? ''} onChange={(e) => param('obfsPassword', e.target.value)} autoComplete="off" />
                    </Field>
                  )}
                </>
              )}
              {sec === 'tls' && (
                <Field
                  label="证书指纹 (SHA-256)"
                  className="md:col-span-2"
                  hint="服务器使用自签证书时填写。新版 Xray 已不支持「跳过证书验证」,改为固定证书指纹。"
                >
                  <div className="flex gap-2">
                    <Input
                      className="font-mono text-xs"
                      value={p.pcs ?? ''}
                      onChange={(e) => param('pcs', e.target.value)}
                      placeholder="64 位十六进制,可带冒号"
                      spellCheck={false}
                    />
                    {id && proto !== 'hysteria2' && (
                      <Button type="button" tooltip="连接服务器读取当前证书的指纹" loading={pin.isPending} onClick={() => pin.mutate()}>
                        <Fingerprint className="size-4" /> 获取
                      </Button>
                    )}
                  </div>
                </Field>
              )}
            </>
          )}
        </div>
      )}
    </Dialog>
  )
}
