export const instructionPrefix = "agent.harness_instructions.";

export interface InstructionLevel {
  text?: string;
  disabled?: boolean;
}

export interface HarnessInstructions extends InstructionLevel {
  models?: Record<string, InstructionLevel>;
}

// GET /api/config/snapshot supplies one row per registered harness, including
// harnesses with no shipped text. Only the Global layer contains user edits.
export interface InstructionEntry {
  key: string;
  editable: boolean;
  default: HarnessInstructions;
  value: HarnessInstructions;
  layers: { scope: string; selected?: HarnessInstructions }[];
}

// POST /api/config/set merges only supplied fields. POST /api/config/reset
// clears one level, preserving the harness's other levels and model IDs.
export type InstructionChange = {
  scope: "global";
  key: string;
} & (
  | { action: "set"; selectors: Record<string, never>; value: HarnessInstructions }
  | { action: "reset"; selectors: { model?: string }; value?: never }
);
