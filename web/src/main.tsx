import { StrictMode, type ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
import { createBrowserRouter, Navigate, RouterProvider } from 'react-router'
import { QueryCache, QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query'
import './i18n'
import './index.css'
import { ApiError } from './api/client'
import { Layout } from './components/Layout'
import { Login } from './pages/Login'
import { Overview } from './pages/Overview'
import { ClusterDetail } from './pages/ClusterDetail'
import { SchedulePage } from './pages/SchedulePage'
import { Recipes } from './pages/Recipes'
import { JobDetail, Jobs } from './pages/Jobs'
import { Alarms } from './pages/Alarms'
import { Admin } from './pages/Admin'
import { Products } from './pages/Products'
import { meQuery } from './components/useMe'

const queryClient = new QueryClient({
  queryCache: new QueryCache({
    onError: (e) => {
      if (e instanceof ApiError && e.status === 401 && location.pathname !== '/login') location.assign('/login')
    },
  }),
  defaultOptions: { queries: { retry: (n, e) => !(e instanceof ApiError && e.status < 500) && n < 2 } },
})

function RequireAuth({ children }: { children: ReactNode }) {
  const me = useQuery(meQuery)
  if (me.isPending) return null
  if (me.isError) return <Navigate to="/login" replace />
  return children
}

const router = createBrowserRouter([
  { path: '/login', element: <Login /> },
  {
    element: <RequireAuth><Layout /></RequireAuth>,
    children: [
      { path: '/', element: <Overview /> },
      { path: '/clusters/:id', element: <ClusterDetail /> },
      { path: '/schedule', element: <SchedulePage /> },
      { path: '/recipes', element: <Recipes /> },
      { path: '/jobs', element: <Jobs /> },
      { path: '/jobs/:id', element: <JobDetail /> },
      { path: '/alarms', element: <Alarms /> },
      { path: '/admin', element: <Admin /> },
      { path: '/products', element: <Products /> },
      { path: '/devices', element: <Navigate to="/admin" replace /> },
      { path: '*', element: <Navigate to="/" replace /> },
    ],
  },
])

if (import.meta.env.VITE_MOCK === '1') await import('./mock')
// Not in dev: a cached shell would hide Vite's hot reload.
if (import.meta.env.PROD && 'serviceWorker' in navigator) void navigator.serviceWorker.register('/sw.js')

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  </StrictMode>,
)
