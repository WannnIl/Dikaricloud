import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react';
import { ApiRequestError, authApi, setUnauthorizedListener } from '../api/client';
import type { StoragePoolInfo, User } from '../types/api';

interface AuthContextValue {
  user: User | null;
  storagePool: StoragePoolInfo | null;
  chunkSizeBytes: number;
  isLoading: boolean;
  login: (identifier: string, password: string, totpCode?: string) => Promise<{ requiresTwoFactor?: boolean }>;
  registerWithInvite: (payload: {
    inviteCode: string;
    username: string;
    email: string;
    displayName: string;
    password: string;
  }) => Promise<void>;
  updateProfile: typeof authApi.updateProfile;
  logout: () => Promise<void>;
  refreshUser: () => Promise<void>;
}

const AuthContext = createContext<AuthContextValue | null>(null);
const DEFAULT_CHUNK_BYTES = 10 * 1024 * 1024;

export function AuthProvider({ children }: { children: ReactNode }) {
  const [user, setUser] = useState<User | null>(null);
  const [storagePool, setStoragePool] = useState<StoragePoolInfo | null>(null);
  const [chunkSizeBytes, setChunkSizeBytes] = useState<number>(DEFAULT_CHUNK_BYTES);
  const [isLoading, setIsLoading] = useState<boolean>(true);
  const requestVersion = useRef(0);
  const clearSession = useCallback(() => {
    requestVersion.current++;
    setUser(null);
    setStoragePool(null);
    setChunkSizeBytes(DEFAULT_CHUNK_BYTES);
  }, []);

  const refreshUser = useCallback(async () => {
    const version = ++requestVersion.current;
    try {
      const res = await authApi.me();
      if (version !== requestVersion.current) return;
      setUser(res.user);
      setStoragePool(res.storagePool || null);
      if (res.chunkSizeBytes > 0) {
        setChunkSizeBytes(res.chunkSizeBytes);
      }
    } catch (err) {
      if (version === requestVersion.current && err instanceof ApiRequestError && err.status === 401) clearSession();
    }
  }, [clearSession]);

  useEffect(() => {
    setUnauthorizedListener(clearSession);
    refreshUser().finally(() => setIsLoading(false));
    return () => setUnauthorizedListener(null);
  }, [clearSession, refreshUser]);

  const login = async (identifier: string, password: string, totpCode?: string) => {
    const res = await authApi.login(identifier, password, totpCode);
    if (res.requiresTwoFactor) {
      return { requiresTwoFactor: true };
    }
    if (res.user) {
      setUser(res.user);
      if (res.storagePool) setStoragePool(res.storagePool);
      await refreshUser();
    }
    return { requiresTwoFactor: false };
  };

  const registerWithInvite = async (payload: {
    inviteCode: string;
    username: string;
    email: string;
    displayName: string;
    password: string;
  }) => {
    const res = await authApi.registerInvite(payload);
    setUser(res.user);
    setStoragePool(res.storagePool || null);
    await refreshUser();
  };

  const updateProfile: typeof authApi.updateProfile = async (profile, password) => {
    const accountId = user?.id;
    const saved = await authApi.updateProfile(profile, password);
    setUser(current => current && current.id === accountId ? { ...current, ...saved } : current);
    await refreshUser();
    return saved;
  };

  const logout = async () => {
    try {
      await authApi.logout();
    } catch (err) {
      if (!(err instanceof ApiRequestError && err.status === 401)) throw err;
    }
    clearSession();
  };

  return (
    <AuthContext.Provider value={{ user, storagePool, chunkSizeBytes, isLoading, login, registerWithInvite, updateProfile, logout, refreshUser }}>
      {children}
    </AuthContext.Provider>
  );
}

export function useAuth() {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth must be used within AuthProvider');
  return ctx;
}
