import { describe, expect, it } from "vitest";
import { HEALTH_COLOR, formatModifier } from "./characterDisplay";

describe("formatModifier", () => {
	it("always signs the number", () => {
		expect(formatModifier(3)).toBe("+3");
		expect(formatModifier(0)).toBe("+0");
		expect(formatModifier(-2)).toBe("-2");
	});
});

describe("HEALTH_COLOR", () => {
	it("covers every health bucket with a distinct chip color", () => {
		expect(HEALTH_COLOR).toEqual({
			Healthy: "success",
			Wounded: "warning",
			Bloodied: "error",
			Down: "default",
		});
	});
});
