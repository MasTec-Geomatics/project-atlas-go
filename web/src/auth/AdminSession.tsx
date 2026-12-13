import { ClerkProvider, SignInButton, UserButton, useAuth } from "@clerk/react";
import { Alert, Button, Group, Loader, Stack } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { type ReactNode, useLayoutEffect, useState } from "react";

import { setSessionTokenProvider } from "@/api/fetcher";

export function AdminSession({ children }: { children: ReactNode }) {
  const key = import.meta.env.VITE_CLERK_PUBLISHABLE_KEY;
  if (!key) {
    return <Alert title="Reference administration unavailable">Sign-in is not configured.</Alert>;
  }
  return (
    <ClerkProvider publishableKey={key}>
      <Session>{children}</Session>
    </ClerkProvider>
  );
}

function Session({ children }: { children: ReactNode }) {
  const { getToken, isLoaded, isSignedIn, sessionId } = useAuth();
  if (!isLoaded) return <Loader aria-label="Loading sign-in" />;
  if (!isSignedIn) {
    return (
      <Stack p="xl" align="flex-start">
        <SignInButton mode="modal">
          <Button>Sign in to Project Atlas</Button>
        </SignInButton>
      </Stack>
    );
  }
  return (
    <SignedInSession key={sessionId} getToken={getToken}>
      {children}
    </SignedInSession>
  );
}

function SignedInSession({
  children,
  getToken,
}: {
  children: ReactNode;
  getToken: () => Promise<string | null>;
}) {
  const [queryClient] = useState(() => new QueryClient());
  useLayoutEffect(() => setSessionTokenProvider(getToken), [getToken]);
  return (
    <QueryClientProvider client={queryClient}>
      <Group justify="flex-end" p="sm">
        <UserButton />
      </Group>
      {children}
    </QueryClientProvider>
  );
}
