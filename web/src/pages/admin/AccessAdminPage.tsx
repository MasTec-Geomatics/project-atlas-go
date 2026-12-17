import {
  Alert,
  Anchor,
  Badge,
  Button,
  Checkbox,
  Group,
  Loader,
  NativeSelect,
  Paper,
  SimpleGrid,
  Stack,
  Text,
  TextInput,
  Title,
} from "@mantine/core";
import { useForm } from "@tanstack/react-form";
import { Link } from "@tanstack/react-router";
import { useState } from "react";
import { z } from "zod";

import {
  type AccessUser,
  type AccessRole,
  type AccessChange,
  useChangeAccessAdmin,
  useGetAccessAdmin,
} from "@/api/generated";

type Save = (change: AccessChange) => void;

export function AccessAdminPage() {
  const query = useGetAccessAdmin({ query: { retry: false } });
  const [adding, setAdding] = useState(false);
  const [userId, setUserId] = useState("");
  const [roleId, setRoleId] = useState("");
  const change = useChangeAccessAdmin({
    mutation: {
      onSuccess: async (_, { data }) => {
        if (data.action === "create_user") setAdding(false);
        const updated = await query.refetch();
        if (data.action === "create_role" && updated.data?.status === 200) {
          setRoleId(updated.data.data.roles.find((r) => r.name === data.name)?.id ?? "");
        }
      },
      onError: (error) => {
        if (error.status === 409) return query.refetch();
      },
    },
  });
  const save: Save = (data) => change.mutate({ data });
  if (query.isPending) return <Loader m="xl" aria-label="Loading access settings" />;
  if (query.isError || query.data?.status !== 200)
    return (
      <Alert color="red" title="Access settings unavailable">
        <Button variant="light" onClick={() => void query.refetch()}>
          Retry
        </Button>
      </Alert>
    );
  const { users, roles, permissions } = query.data.data;
  const user = users.find((item) => item.id === userId);
  const role = roles.find((item) => item.id === roleId);
  return (
    <Stack gap="xl" p="xl" maw={1120} mx="auto">
      <Anchor component={Link} to="/">
        Project Atlas
      </Anchor>
      <Title>Users and roles</Title>
      {change.isError && (
        <Alert color="red">
          {change.error.status === 409
            ? "Review the latest users and roles before trying again."
            : "Could not save the change. Check the details and try again."}
        </Alert>
      )}
      {change.isSuccess && (
        <Text role="status" c="green">
          Access settings saved.
        </Text>
      )}
      <fieldset style={{ border: 0, minWidth: 0 }} disabled={change.isPending || query.isFetching}>
        <SimpleGrid cols={{ base: 1, sm: 2 }} spacing="xl">
          <Paper withBorder p="lg">
            <Stack>
              <Group justify="space-between">
                <Title order={2}>Users</Title>
                <Button variant="light" onClick={() => setAdding(!adding)}>
                  {adding ? "Cancel" : "Add user"}
                </Button>
              </Group>
              {adding ? (
                <NewUser save={save} />
              ) : (
                <>
                  <NativeSelect
                    label="User"
                    value={userId}
                    onChange={(e) => setUserId(e.currentTarget.value)}
                    data={[
                      { value: "", label: "Select a user" },
                      ...users.map((item) => ({
                        value: item.id,
                        label: item.name + " (" + item.email + ")",
                      })),
                    ]}
                  />
                  {user && (
                    <UserRoles
                      key={user.id + "-" + user.version}
                      user={user}
                      roles={roles}
                      save={save}
                    />
                  )}
                </>
              )}
            </Stack>
          </Paper>
          <Paper withBorder p="lg">
            <Stack>
              <Title order={2}>Roles and permissions</Title>
              <NativeSelect
                label="Role"
                value={roleId}
                onChange={(e) => setRoleId(e.currentTarget.value)}
                data={[
                  { value: "", label: "New role" },
                  ...roles.map((item) => ({ value: item.id, label: item.name })),
                ]}
              />
              <RoleEditor
                key={role ? role.id + "-" + role.version : "new"}
                role={role}
                permissions={permissions}
                save={save}
              />
            </Stack>
          </Paper>
        </SimpleGrid>
      </fieldset>
    </Stack>
  );
}

function UserRoles({ user, roles, save }: { user: AccessUser; roles: AccessRole[]; save: Save }) {
  const [roleId, setRoleId] = useState("");
  const available = roles.filter((role) => !user.assignments.some((a) => a.role_id === role.id));
  const selected = available.find((r) => r.id === roleId);
  const active = user.status === "active";
  if (!active && user.status !== "inactive") {
    return (
      <Text>
        Ask a database administrator to verify and link this pending user before activation.
      </Text>
    );
  }
  return (
    <>
      <Group justify="space-between">
        <Badge color={active ? "green" : "gray"}>{user.status}</Badge>
        <Button
          variant="subtle"
          color={active ? "red" : "blue"}
          onClick={() => {
            if (
              active &&
              !window.confirm("Deactivate " + user.name + " and remove their Atlas roles?")
            )
              return;
            save({
              action: active ? "deactivate" : "activate",
              user_id: user.id,
              version: user.version,
            });
          }}
        >
          {active ? "Deactivate" : "Activate"}
        </Button>
      </Group>
      <Title order={3}>Assigned roles</Title>
      {user.assignments.length === 0 && <Text c="dimmed">No roles assigned</Text>}
      {user.assignments.map((assignment) => {
        const role = roles.find((r) => r.id === assignment.role_id);
        if (!role) return null;
        return (
          <Group justify="space-between" key={assignment.assignment_id}>
            <Text>{role.name}</Text>
            <Button
              variant="subtle"
              color="red"
              aria-label={"Revoke " + role.name}
              onClick={() =>
                save({
                  action: "revoke",
                  user_id: user.id,
                  role_id: role.id,
                  version: role.version,
                  assignment_id: assignment.assignment_id,
                })
              }
            >
              Revoke
            </Button>
          </Group>
        );
      })}
      {active && available.length > 0 && (
        <>
          <NativeSelect
            label="Role to assign"
            value={selected?.id ?? ""}
            onChange={(e) => setRoleId(e.currentTarget.value)}
            data={[
              { value: "", label: "Select a role" },
              ...available.map((r) => ({ value: r.id, label: r.name })),
            ]}
          />
          {selected && <Text size="sm">{selected.permissions.join(", ") || "No permissions"}</Text>}
          <Button
            disabled={!selected}
            onClick={() => {
              if (selected)
                save({
                  action: "assign",
                  user_id: user.id,
                  role_id: selected.id,
                  version: selected.version,
                });
            }}
          >
            Assign role
          </Button>
        </>
      )}
    </>
  );
}

const userSchema = z.object({
  name: z.string().trim().min(1, "Enter a name."),
  email: z.email(),
  subject: z.string().trim().min(1, "Enter the account ID from the sign-in provider."),
});

function NewUser({ save }: { save: Save }) {
  const form = useForm({
    defaultValues: { name: "", email: "", subject: "" },
    validators: { onSubmit: userSchema },
    onSubmit: ({ value }) => save({ action: "create_user", ...userSchema.parse(value) }),
  });
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void form.handleSubmit();
      }}
    >
      <Stack>
        <Text size="sm">
          Verify the account ID with your sign-in provider. New users are active and have no roles.
        </Text>
        {(
          [
            ["name", "Name"],
            ["email", "Email"],
            ["subject", "Provider user ID"],
          ] as const
        ).map(([name, label]) => (
          <form.Field name={name} key={name}>
            {(field) => (
              <TextInput
                label={label}
                value={field.state.value}
                onChange={(e) => field.handleChange(e.currentTarget.value)}
                error={field.state.meta.errors[0]?.message}
              />
            )}
          </form.Field>
        ))}
        <Button type="submit">Create user</Button>
      </Stack>
    </form>
  );
}

function RoleEditor({
  role,
  permissions,
  save,
}: {
  role?: AccessRole;
  permissions: string[];
  save: Save;
}) {
  const form = useForm({
    defaultValues: { name: role?.name ?? "", permissions: role?.permissions ?? [] },
    validators: {
      onSubmit: z.object({
        name: z.string().trim().min(1, "Enter a role name."),
        permissions: z.array(z.string()),
      }),
    },
    onSubmit: ({ value }) =>
      save({
        ...(role
          ? { action: "edit_role", role_id: role.id, version: role.version }
          : { action: "create_role" }),
        name: value.name.trim(),
        permissions: value.permissions,
      }),
  });
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        void form.handleSubmit();
      }}
    >
      <Stack>
        <form.Field name="name">
          {(field) => (
            <TextInput
              label="Role name"
              value={field.state.value}
              onChange={(e) => field.handleChange(e.currentTarget.value)}
              error={field.state.meta.errors[0]?.message}
            />
          )}
        </form.Field>
        <form.Field name="permissions">
          {(field) => (
            <Checkbox.Group
              label="Permissions"
              value={field.state.value}
              onChange={(values) => field.handleChange(values)}
            >
              <SimpleGrid cols={{ base: 1, md: 2 }} mt="sm" spacing="sm">
                {permissions.map((permission) => (
                  <Checkbox key={permission} value={permission} label={permission} />
                ))}
              </SimpleGrid>
            </Checkbox.Group>
          )}
        </form.Field>
        {role && <Text size="sm">Changes apply to everyone with this role.</Text>}
        <Button type="submit">{role ? "Save role" : "Create role"}</Button>
      </Stack>
    </form>
  );
}
