import { Anchor, Group, Stack, Text, Title } from "@mantine/core";
import { Link } from "@tanstack/react-router";

/**
 * Homepage: the project title with its version, and links to administration pages.
 */
export function HomePage() {
  const version = import.meta.env.VITE_APP_VERSION;
  const versionLabel = version ? `v${version.replace(/^v/, "")}` : "dev";

  return (
    <Stack p="xl" gap="sm">
      <Group gap="xs" align="baseline">
        <Title>Project Atlas</Title>
        <Text size="sm" c="dimmed">
          {versionLabel}
        </Text>
      </Group>

      <Anchor component={Link} to="/admin/reference">
        Reference Loaders
      </Anchor>
      <Anchor component={Link} to="/admin/access">
        Users and roles
      </Anchor>
    </Stack>
  );
}
