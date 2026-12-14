import { act, renderHook } from "@testing-library/react";
import { expect, it, vi } from "vite-plus/test";

import { saveDateSettings, useDateSettings } from "./dateSettings";

it.each(["local", "America/Chicago", "UTC", "Not/AZone", ""])(
  "validates saved time zone %s",
  (timeZone) => {
    localStorage.setItem("atlas.dates", JSON.stringify({ timeZone, style: "full" }));
    const { result } = renderHook(useDateSettings);
    expect(result.current).toEqual({
      timeZone: ["", "Not/AZone"].includes(timeZone) ? "local" : timeZone,
      style: "full",
    });
  },
);

it("updates the in-memory fallback after saving the original settings again", () => {
  const original = { timeZone: "UTC", style: "relative" as const };
  saveDateSettings(original);
  const { result } = renderHook(useDateSettings);
  const write = vi.spyOn(Storage.prototype, "setItem").mockImplementationOnce(() => {
    throw new Error("storage unavailable");
  });
  try {
    act(() => saveDateSettings({ ...original, timeZone: "America/Chicago" }));
    expect(result.current.timeZone).toBe("America/Chicago");
    act(() => saveDateSettings(original));
    expect(result.current).toEqual(original);
  } finally {
    write.mockRestore();
  }
});
