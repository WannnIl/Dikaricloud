import { BrowserRouter, Navigate, Outlet, Route, Routes } from 'react-router-dom';
import { AppShell } from './components/layout/AppShell';
import { AuthProvider, useAuth } from './contexts/AuthContext';
import { ThemeProvider } from './contexts/ThemeContext';
import { ToastProvider } from './contexts/ToastContext';
import { UploadProvider } from './contexts/UploadContext';
import { AdminPage } from './pages/AdminPage';
import { DrivePage } from './pages/DrivePage';
import { LoginPage } from './pages/LoginPage';
import { PublicSharePage } from './pages/PublicSharePage';
import { SharedWithMePage } from './pages/SharedWithMePage';
import { SharesPage } from './pages/SharesPage';
import { TrashPage } from './pages/TrashPage';

function ProtectedRoutes() {
  const { user, isLoading } = useAuth();
  if (isLoading) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-zinc-50 dark:bg-zinc-950 text-xs text-zinc-500">
        Memuat sesi Dikaricloud...
      </div>
    );
  }
  if (!user) {
    return <Navigate to="/login" replace />;
  }
  return (
    <AppShell>
      <Outlet />
    </AppShell>
  );
}

function AdminRoute() {
  const { user } = useAuth();
  if (!user || user.role !== 'ADMIN') {
    return <Navigate to="/drive" replace />;
  }
  return <AdminPage />;
}

export function App() {
  return (
    <ThemeProvider>
      <ToastProvider>
        <AuthProvider>
          <UploadProvider>
            <BrowserRouter>
              <Routes>
                <Route path="/login" element={<LoginPage />} />
                <Route path="/s/:token" element={<PublicSharePage />} />

                <Route element={<ProtectedRoutes />}>
                  <Route path="/drive" element={<DrivePage />} />
                  <Route path="/shared" element={<SharedWithMePage />} />
                  <Route path="/shares" element={<SharesPage />} />
                  <Route path="/trash" element={<TrashPage />} />
                  <Route path="/admin" element={<AdminRoute />} />
                </Route>

                <Route path="*" element={<Navigate to="/drive" replace />} />
              </Routes>
            </BrowserRouter>
          </UploadProvider>
        </AuthProvider>
      </ToastProvider>
    </ThemeProvider>
  );
}
