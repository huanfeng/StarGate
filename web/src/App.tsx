import { MutationCache, QueryClient, QueryClientProvider, useQuery, useQueryClient } from '@tanstack/react-query'
import { MotionConfig } from 'motion/react'
import { useEffect } from 'react'
import { BrowserRouter, Route, Routes } from 'react-router-dom'
import { Toaster } from 'sonner'
import { AppShell } from './components/AppShell'
import { TooltipProvider } from './shared/ui/tooltip'
import { api, ApiError } from './lib/api'
import ComponentsPage from './pages/Components'
import Dashboard from './pages/Dashboard'
import Devices from './pages/Devices'
import Login from './pages/Login'
import Inbounds from './pages/Inbounds'
import Traffic from './pages/Traffic'
import Connections from './pages/Connections'
import Logs from './pages/Logs'
import Nodes from './pages/Nodes'
import Rules from './pages/Rules'
import SettingsPage from './pages/Settings'

// 任何修改操作完成后都刷新「待应用的更改」
const queryClient: QueryClient = new QueryClient({
  defaultOptions: { queries: { retry: false, refetchOnWindowFocus: true, staleTime: 3000 } },
  mutationCache: new MutationCache({ onSettled: () => queryClient.invalidateQueries({ queryKey: ['changes'] }) }),
})

function Gate() {
  const qc = useQueryClient()
  const me = useQuery({ queryKey: ['me'], queryFn: () => api<{ username: string }>('/api/auth/me') })
  useEffect(() => {
    const h = () => qc.invalidateQueries({ queryKey: ['me'] })
    window.addEventListener('pgm:unauthorized', h)
    return () => window.removeEventListener('pgm:unauthorized', h)
  }, [qc])
  if (me.isLoading) return null
  if (me.error instanceof ApiError && me.error.status === 401) return <Login />
  if (!me.data) return <p className="p-6 text-sm text-muted">无法连接到服务</p>
  return (
    <Routes>
      <Route element={<AppShell username={me.data.username} />}>
        <Route index element={<Dashboard />} />
        <Route path="nodes" element={<Nodes />} />
        <Route path="rules" element={<Rules />} />
        <Route path="devices" element={<Devices />} />
        <Route path="inbounds" element={<Inbounds />} />
        <Route path="components" element={<ComponentsPage />} />
        <Route path="logs" element={<Logs />} />
        <Route path="connections" element={<Connections />} />
        <Route path="traffic" element={<Traffic />} />
        <Route path="settings" element={<SettingsPage />} />
      </Route>
    </Routes>
  )
}

export default function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <MotionConfig reducedMotion="user">
        <TooltipProvider>
          <BrowserRouter>
            <Gate />
          </BrowserRouter>
          <Toaster position="top-center" richColors />
        </TooltipProvider>
      </MotionConfig>
    </QueryClientProvider>
  )
}
