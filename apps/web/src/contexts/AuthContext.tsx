import { createContext, useContext, useState, useEffect, useCallback, ReactNode } from 'react';
import type { User, LoginRequest } from '@/types/api';
import {
  ApiRequestError,
  authApi,
  onAuthChange,
  isAuthenticated as checkAuth,
  clearTokens,
} from '@/lib/api-client';

/** How long to wait before asking a server that did not answer again; the last one repeats. */
const RETRY_DELAYS = [2_000, 5_000, 10_000, 20_000];

interface AuthContextType {
  user: User | null;
  isAuthenticated: boolean;
  isLoading: boolean;
  /** While loading: the server could not say whether there is a session, and is being asked again */
  isUnavailable: boolean;
  error: string | null;
  login: (credentials: LoginRequest) => Promise<void>;
  logout: () => Promise<void>;
  /** Reloads the profile, e.g. after joining an organization */
  refreshUser: () => Promise<void>;
  clearError: () => void;
}

const AuthContext = createContext<AuthContextType | null>(null);

export const useAuth = () => {
  const context = useContext(AuthContext);
  if (!context) {
    throw new Error('useAuth must be used within AuthProvider');
  }
  return context;
};

interface AuthProviderProps {
  children: ReactNode;
}

export const AuthProvider = ({ children }: AuthProviderProps) => {
  const [user, setUser] = useState<User | null>(null);
  const [isAuthenticated, setIsAuthenticated] = useState(checkAuth());
  const [isLoading, setIsLoading] = useState(true);
  const [isUnavailable, setIsUnavailable] = useState(false);
  const [error, setError] = useState<string | null>(null);

  // Subscribe to auth changes
  useEffect(() => {
    const unsubscribe = onAuthChange((authenticated) => {
      setIsAuthenticated(authenticated);
      if (!authenticated) {
        setUser(null);
      }
    });
    return () => {
      unsubscribe();
    };
  }, []);

  // On page load, restore the session from the refresh cookie and load the user
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    let stopped = false;

    const loadUser = async (attempt: number) => {
      try {
        if (checkAuth() || (await authApi.restoreSession())) {
          setUser(await authApi.me());
        }
      } catch (err) {
        const refused = err instanceof ApiRequestError && err.status < 500 && err.status !== 429;
        if (refused) {
          clearTokens();
        } else {
          if (stopped) return;
          setIsUnavailable(true);
          const delay = RETRY_DELAYS[Math.min(attempt, RETRY_DELAYS.length - 1)];
          timer = setTimeout(() => void loadUser(attempt + 1), delay);
          return;
        }
      }
      setIsUnavailable(false);
      setIsLoading(false);
    };

    void loadUser(0);
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, []);

  const login = useCallback(async (credentials: LoginRequest) => {
    setError(null);
    setIsLoading(true);

    try {
      await authApi.login(credentials);
      const userData = await authApi.me();
      setUser(userData);
    } catch (err) {
      const message = err instanceof Error ? err.message : 'Login failed';
      setError(message);
      throw err;
    } finally {
      setIsLoading(false);
    }
  }, []);

  const logout = useCallback(async () => {
    setIsLoading(true);
    try {
      await authApi.logout();
    } finally {
      setUser(null);
      setIsLoading(false);
    }
  }, []);

  const refreshUser = useCallback(async () => {
    setUser(await authApi.me());
  }, []);

  const clearError = useCallback(() => {
    setError(null);
  }, []);

  return (
    <AuthContext.Provider
      value={{
        user,
        isAuthenticated,
        isLoading,
        isUnavailable,
        error,
        login,
        logout,
        refreshUser,
        clearError,
      }}
    >
      {children}
    </AuthContext.Provider>
  );
};
