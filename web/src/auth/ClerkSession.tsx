import { ClerkProvider, SignInButton, UserButton, useAuth } from "@clerk/react";
import { Alert, Button } from "@mantine/core";

import type { SessionProviderProps } from "@/auth/AdminSession";

export function ClerkSession({ children }: SessionProviderProps) {
  const key = import.meta.env.VITE_CLERK_PUBLISHABLE_KEY;
  if (!key) {
    return <Alert title="Reference administration unavailable">Sign-in is not configured.</Alert>;
  }
  return (
    <ClerkProvider publishableKey={key}>
      <ClerkState>{children}</ClerkState>
    </ClerkProvider>
  );
}

function ClerkState({ children }: SessionProviderProps) {
  const { getToken, isLoaded, isSignedIn, sessionId } = useAuth();
  if (!isLoaded) return children({ status: "loading" });
  if (!isSignedIn) {
    return children({
      status: "signedOut",
      signIn: (
        <SignInButton mode="modal">
          <Button>Sign in to Project Atlas</Button>
        </SignInButton>
      ),
    });
  }
  return children({
    status: "signedIn",
    sessionId,
    accountMenu: <UserButton />,
    getToken: async () => {
      try {
        return await getToken();
      } catch {
        throw new Error("Session token unavailable");
      }
    },
  });
}
