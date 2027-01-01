import {
  createContext,
  useContext,
  useState,
  useEffect,
  useCallback,
  useRef,
  ReactNode,
} from 'react';
import type { User, LoginRequest } from '@/types/api';
import {
  ApiRequestError,
  SessionEndedError,
  authApi,
  onAuthChange,
  isAuthenticated as checkAuth,
  clearTokens,
  isSessionOver,
  isAuditOutcomeError,
} from '@/lib/api-client';
import { toast } from '@/hooks/use-toast';

/** How long to wait before asking a server that did not answer again; the last one repeats. */
const RETRY_DELAYS = [2_000, 5_000, 10_000, 20_000];
/** How long an unanswered request may keep the page on "Loading" before it says why. */
const SLOW_AFTER = 8_000;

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
  const pendingLogout = useRef<Promise<void> | null>(null);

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

    // Only the page changes when the server is slow. The request goes on: cancelling a refresh that
    // the server has already carried out would lose the new cookie, and with it the session.
    const slow = setTimeout(() => setIsUnavailable(true), SLOW_AFTER);

    const loadUser = async (attempt: number) => {
      try {
        if (checkAuth() || (await authApi.restoreSession())) {
          setUser(await authApi.me());
        }
      } catch (err) {
        const refused =
          err instanceof SessionEndedError ||
          (err instanceof ApiRequestError &&
            // The account may have been deleted since the session was refreshed
            (isSessionOver(err.status, err.code) || err.code === 'user_not_found'));
        if (refused) {
          clearTokens();
        } else {
          if (stopped) return;
          setError(isAuditOutcomeError(err) ? err.message : null);
          setIsUnavailable(true);
          const delay = RETRY_DELAYS[Math.min(attempt, RETRY_DELAYS.length - 1)];
          timer = setTimeout(() => void loadUser(attempt + 1), delay);
          return;
        }
      }
      clearTimeout(slow);
      setError(null);
      setIsUnavailable(false);
      setIsLoading(false);
    };

    void loadUser(0);
    return () => {
      stopped = true;
      clearTimeout(timer);
      clearTimeout(slow);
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

  const logout = useCallback(() => {
    if (pendingLogout.current) return pendingLogout.current;
    pendingLogout.current = authApi
      .logout()
      .catch((err: unknown) => {
        toast({
          title: 'Could not log out',
          description: err instanceof Error ? err.message : 'Please try again.',
          variant: 'destructive',
        });
        throw err;
      })
      .finally(() => {
        pendingLogout.current = null;
      });
    return pendingLogout.current;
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
