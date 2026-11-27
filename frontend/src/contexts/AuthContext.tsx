import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react';
import { authApi, setUnauthorizedListener } from '../api/client';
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

  const refreshUser = useCallback(async () => {
    try {
      const res = await authApi.me();
      setUser(res.user);
      setStoragePool(res.storagePool || null);
      if (res.chunkSizeBytes > 0) {
        setChunkSizeBytes(res.chunkSizeBytes);
      }
    } catch {
      setUser(null);
      setStoragePool(null);
    }
  }, []);

  useEffect(() => {
    setUnauthorizedListener(() => {
      setUser(null);
      setStoragePool(null);
    });
    refreshUser().finally(() => setIsLoading(false));
    return () => setUnauthorizedListener(null);
  }, [refreshUser]);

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

  const logout = async () => {
    try {
      await authApi.logout();
    } finally {
      setUser(null);
      setStoragePool(null);
    }
  };

  return (
    <AuthContext.Provider value={{ user, storagePool, chunkSizeBytes, isLoading, login, registerWithInvite, logout, refreshUser }}>
      {children}
    </AuthContext.Provider>
  );
}

export function useAuth() {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error('useAuth must be used within AuthProvider');
  return ctx;
}
