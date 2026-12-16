import { Group, Loader, Stack } from "@mantine/core";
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
  const [queryClient] = useState(() => new QueryClient());
  // A provider can refresh its token callback without replacing the session.
  const token = useRef(session.getToken);
  useLayoutEffect(() => {
    token.current = session.getToken;
  }, [session.getToken]);
  useLayoutEffect(() => {
    const clear = setSessionTokenProvider(() => token.current());
    return () => {
      clear();
      queryClient.clear();
    };
  }, [queryClient]);

  return (
    <QueryClientProvider client={queryClient}>
      <Group justify="flex-end" p="sm">
        {session.accountMenu}
      </Group>
      {children}
    </QueryClientProvider>
  );
}
