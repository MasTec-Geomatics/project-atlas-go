import { Alert, Button, Group, Loader, Stack } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { type ComponentType, type ReactNode, useLayoutEffect, useRef, useState } from "react";

import { setSessionTokenProvider } from "@/api/fetcher";
import { ClerkSession } from "@/auth/ClerkSession";

interface SignedIn {
  status: "signedIn";
  sessionId: string;
  getToken: () => Promise<string | null>;
  accountMenu: ReactNode;
}

type Session = { status: "loading" } | { status: "signedOut"; signIn: ReactNode } | SignedIn;

export interface SessionProviderProps {
  children: (session: Session) => ReactNode;
}

export function AdminSession({
  children,
  provider: Provider = ClerkSession,
}: {
  children: ReactNode;
  provider?: ComponentType<SessionProviderProps>;
}) {
  return (
    <Provider>
      {(session) => {
        if (session.status === "loading") return <Loader aria-label="Loading sign-in" />;
        if (session.status === "signedOut") {
          return (
            <Stack p="xl" align="flex-start">
              {session.signIn}
            </Stack>
          );
        }
        return (
          <SignedInSession key={session.sessionId} session={session}>
            {children}
          </SignedInSession>
        );
      }}
    </Provider>
  );
}

function SignedInSession({ children, session }: { children: ReactNode; session: SignedIn }) {
  const [denied, setDenied] = useState(false);
  const [queryClient] = useState(() => new QueryClient());
  // A provider can refresh its token callback without replacing the session.
  const token = useRef(session.getToken);
  useLayoutEffect(() => {
    token.current = session.getToken;
  }, [session.getToken]);
  useLayoutEffect(() => {
    if (denied) return;
    const clear = setSessionTokenProvider(
      () => token.current(),
      () => setDenied(true),
    );
    return () => {
      clear();
      queryClient.clear();
    };
  }, [denied, queryClient]);

  return (
    <QueryClientProvider client={queryClient}>
      <Group justify="flex-end" p="sm">
        {session.accountMenu}
      </Group>
      {denied ? (
        <Alert title="Reference access denied" color="red">
          <Stack align="start">
            Sign in again or check your permissions before retrying.
            <Button onClick={() => setDenied(false)}>Retry access</Button>
          </Stack>
        </Alert>
      ) : (
        children
      )}
    </QueryClientProvider>
  );
}
