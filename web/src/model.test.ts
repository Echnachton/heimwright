import { expect, test, vi } from "vitest";
import { Autosave, type SaveState } from "./autosave";
import { freshVar, move } from "./model";

test("freshVar avoids names in use", () => {
  expect(freshVar("user_name", [])).toBe("user_name");
  expect(freshVar("user_name", ["user_name", "user_name_2"])).toBe("user_name_3");
});

test("move stays inside the list", () => {
  expect(move(["a", "b", "c"], 0, 1)).toEqual(["b", "a", "c"]);
  expect(move(["a", "b"], 0, -1)).toEqual(["a", "b"]);
});

test("autosave never overlaps and ends with the latest value", async () => {
  const saved: number[] = [];
  let active = 0;
  const a = new Autosave<number>(async (v) => {
    expect(++active).toBe(1);
    await new Promise((r) => setTimeout(r, 5));
    active--;
    saved.push(v);
  }, () => {}, 0);
  a.set(1);
  const first = a.flush();
  a.set(2);
  a.set(3);
  await Promise.all([first, a.flush()]);
  expect(saved).toEqual([1, 3]);
});

test("autosave keeps the value when a save fails", async () => {
  const states: SaveState[] = [];
  const save = vi.fn().mockRejectedValueOnce(new Error("offline")).mockResolvedValue(undefined);
  const a = new Autosave<string>(save, (s) => states.push(s), 10_000);
  a.set("x");
  await a.flush();
  expect(states.at(-1)).toEqual({ error: new Error("offline") });
  await a.flush();
  expect(save).toHaveBeenLastCalledWith("x");
  expect(states.at(-1)).toBe("saved");
});
