import { Component, lazy, Suspense, type ReactNode } from 'react';
import { BrowserRouter, Navigate, Outlet, Route, Routes, useLocation, useSearchParams } from 'react-router-dom';
import { AuthProvider, useAuth } from './contexts/AuthContext';
import { ThemeProvider } from './contexts/ThemeContext';
import { ToastProvider } from './contexts/ToastContext';
import { UploadProvider } from './contexts/UploadContext';
import { LoginPage } from './pages/LoginPage';
import { LanguageDocument, useLanguage } from './i18n';

const AppShell = lazy(() => import('./components/layout/AppShell').then(({ AppShell }) => ({ default: AppShell })));
const DrivePage = lazy(() => import('./pages/DrivePage').then(({ DrivePage }) => ({ default: DrivePage })));
const DriveVideoPage = lazy(() => import('./pages/DriveVideoPage').then(({ DriveVideoPage }) => ({ default: DriveVideoPage })));
const PublicSharePage = lazy(() => import('./pages/PublicSharePage').then(({ PublicSharePage }) => ({ default: PublicSharePage })));
const SharedWithMePage = lazy(() => import('./pages/SharedWithMePage').then(({ SharedWithMePage }) => ({ default: SharedWithMePage })));
const SharesPage = lazy(() => import('./pages/SharesPage').then(({ SharesPage }) => ({ default: SharesPage })));
const TrashPage = lazy(() => import('./pages/TrashPage').then(({ TrashPage }) => ({ default: TrashPage })));
const SettingsPage = lazy(() => import('./pages/SettingsPage'));
const AdminPage = lazy(() => import('./pages/AdminPage').then(({ AdminPage }) => ({ default: AdminPage })));

function ProtectedRoutes() {
  const { t } = useLanguage();
  const { user, isLoading } = useAuth();
  const location = useLocation();
  if (isLoading) {
    return (
      <PageLoading fullPage>{t('Memuat sesi Dikaricloud…', 'Loading your Dikaricloud session…')}</PageLoading>
    );
  }
  if (!user) {
    return <Navigate to="/login" replace state={{ returnTo: location.pathname + location.search + location.hash }} />;
  }
  return (
    <PageLoad fullPage>
      <AppShell>
        <PageLoad key={location.pathname} admin={location.pathname === '/admin'}>
          <Outlet />
        </PageLoad>
      </AppShell>
    </PageLoad>
  );
}

function PageLoading({ children, fullPage }: { children: ReactNode; fullPage?: boolean }) {
  const layout = fullPage ? 'min-h-screen flex items-center justify-center bg-[var(--paper)]' : 'p-6';
  return <p role="status" className={`${layout} text-sm text-[var(--muted)]`}>{children}</p>;
}

class PageBoundary extends Component<{ children: ReactNode; admin?: boolean }, { failed: boolean }> {
  state = { failed: false };
  static getDerivedStateFromError() { return { failed: true }; }
  render() {
    if (!this.state.failed) return this.props.children;
    return <PageError admin={this.props.admin} />;
  }
}

function PageError({ admin }: { admin?: boolean }) {
  const { t } = useLanguage();
  return <div role="alert" className="p-6 text-sm">
    {admin ? t('Panel admin gagal ditampilkan.', 'Could not display the admin panel.') : t('Halaman gagal dimuat.', 'Could not load the page.')}{' '}
    <button type="button" onClick={() => window.location.reload()} className="font-semibold text-[var(--accent-text)] underline">{t('Muat ulang halaman', 'Reload page')}</button>
  </div>;
}

function PageLoad({ children, fullPage, admin }: { children: ReactNode; fullPage?: boolean; admin?: boolean }) {
  const { t } = useLanguage();
  return <PageBoundary admin={admin}>
    <Suspense fallback={<PageLoading fullPage={fullPage}>{admin ? t('Memuat panel admin…', 'Loading the admin panel…') : t('Memuat halaman…', 'Loading…')}</PageLoading>}>
      {children}
    </Suspense>
  </PageBoundary>;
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
  return <AdminPage />;
}

function SessionUploads({ children }: { children: React.ReactNode }) {
  const { user } = useAuth();
  return <UploadProvider key={user?.id || 'anonymous'}>{children}</UploadProvider>;
}

export function App() {
  return (
    <ThemeProvider>
      <LanguageDocument />
      <ToastProvider>
        <AuthProvider>
          <BrowserRouter>
            <SessionUploads>
              <Routes>
                <Route path="/login" element={<LoginPage />} />
                <Route path="/s/:token" element={<PageLoad fullPage><PublicSharePage /></PageLoad>} />

                <Route element={<ProtectedRoutes />}>
                  <Route path="/drive" element={<DriveRoute />} />
                  <Route path="/shared" element={<SharedWithMePage />} />
                  <Route path="/shares" element={<SharesPage />} />
                  <Route path="/trash" element={<TrashPage />} />
                  <Route path="/settings" element={<SettingsPage />} />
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
