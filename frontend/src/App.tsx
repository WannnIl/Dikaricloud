import { Component, lazy, Suspense, type ReactNode } from 'react';
import { BrowserRouter, Navigate, Outlet, Route, Routes, useLocation, useSearchParams } from 'react-router-dom';
import { AppShell } from './components/layout/AppShell';
import { AuthProvider, useAuth } from './contexts/AuthContext';
import { ThemeProvider } from './contexts/ThemeContext';
import { ToastProvider } from './contexts/ToastContext';
import { UploadProvider } from './contexts/UploadContext';
import { DrivePage } from './pages/DrivePage';
import { DriveVideoPage } from './pages/DriveVideoPage';
import { LoginPage } from './pages/LoginPage';
import { PublicSharePage } from './pages/PublicSharePage';
import { SharedWithMePage } from './pages/SharedWithMePage';
import { SharesPage } from './pages/SharesPage';
import { TrashPage } from './pages/TrashPage';

const AdminPage = lazy(() => import('./pages/AdminPage').then(({ AdminPage }) => ({ default: AdminPage })));

function ProtectedRoutes() {
  const { user, isLoading } = useAuth();
  const location = useLocation();
  if (isLoading) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-[var(--paper)] text-sm text-[var(--muted)]">
        Memuat sesi Dikaricloud…
      </div>
    );
  }
  if (!user) {
    return <Navigate to="/login" replace state={{ returnTo: location.pathname + location.search + location.hash }} />;
  }
  return (
    <AppShell>
      <Outlet />
    </AppShell>
  );
}

class AdminPageBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() { return { failed: true }; }
  render() {
    if (!this.state.failed) return this.props.children;
    return <div role="alert" className="p-6 text-sm">
      Panel admin gagal ditampilkan. <button type="button" onClick={() => window.location.reload()} className="font-semibold text-[var(--accent-text)] underline">Muat ulang halaman</button>
    </div>;
  }
}

function DriveRoute() {
  const [params] = useSearchParams();
  const id = params.get('video');
  return id ? <DriveVideoPage key={id} id={id} /> : <DrivePage />;
}

function AdminRoute() {
  const { user } = useAuth();
  if (!user || user.role !== 'ADMIN') {
    return <Navigate to="/drive" replace />;
  }
  return <AdminPageBoundary><Suspense fallback={<p role="status" className="p-6 text-sm text-[var(--muted)]">Memuat panel admin…</p>}>
    <AdminPage />
  </Suspense></AdminPageBoundary>;
}

function SessionUploads({ children }: { children: React.ReactNode }) {
  const { user } = useAuth();
  return <UploadProvider key={user?.id || 'anonymous'}>{children}</UploadProvider>;
}

export function App() {
  return (
    <ThemeProvider>
      <ToastProvider>
        <AuthProvider>
          <BrowserRouter>
            <SessionUploads>
              <Routes>
                <Route path="/login" element={<LoginPage />} />
                <Route path="/s/:token" element={<PublicSharePage />} />

                <Route element={<ProtectedRoutes />}>
                  <Route path="/drive" element={<DriveRoute />} />
                  <Route path="/shared" element={<SharedWithMePage />} />
                  <Route path="/shares" element={<SharesPage />} />
                  <Route path="/trash" element={<TrashPage />} />
                  <Route path="/admin" element={<AdminRoute />} />
                </Route>

                <Route path="*" element={<Navigate to="/drive" replace />} />
              </Routes>
            </SessionUploads>
          </BrowserRouter>
        </AuthProvider>
      </ToastProvider>
    </ThemeProvider>
  );
}
