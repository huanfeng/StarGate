import { useSearchParams } from 'react-router-dom'
import { Segmented } from '../components/Segmented'
import { TopBar } from '../shared/TopBar'
import { GroupsTab } from './nodes/GroupsTab'
import { NodesTab } from './nodes/NodesTab'
import { SubsTab } from './nodes/SubsTab'

type Tab = 'nodes' | 'subs' | 'groups'
const TABS = [
  ['nodes', '节点'],
  ['subs', '订阅'],
  ['groups', '节点组'],
] as const

export default function Nodes() {
  const [sp, setSp] = useSearchParams()
  const tab = (TABS.find(([k]) => k === sp.get('tab'))?.[0] ?? 'nodes') as Tab
  return (
    <div className="mx-auto grid w-full max-w-5xl gap-4 p-4 md:p-6">
      <TopBar title="节点" />
      <Segmented value={tab} onChange={(t) => setSp(t === 'nodes' ? {} : { tab: t }, { replace: true })} options={TABS} />
      {tab === 'nodes' ? <NodesTab /> : tab === 'subs' ? <SubsTab /> : <GroupsTab />}
    </div>
  )
}
