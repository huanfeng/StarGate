import { cn } from '@star/ui'
export function StatusDot({ on, warn }: { on: boolean; warn?: boolean }) {
  return <span className={cn('inline-block size-2.5 rounded-full', on ? 'bg-success' : warn ? 'bg-warning' : 'bg-muted/50')} />
}
