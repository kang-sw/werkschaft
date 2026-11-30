export type ValueType = "Scalar" | "Vec3" | "Point";
export const MAX_EXPRESSION_NODES = 64;

type Value = { kind: ValueType; constant?: number[] };
type Arity = readonly [min: number, max: number];

const namedArity = new Map<string, Arity>([
  ["pos_of", [1, 1]], ["uv_of", [3, 4]], ["rel", [4, 4]],
  ["local", [4, 4]], ["clock", [1, 3]], ["sig", [1, 1]],
]);
const scalarArity = new Map<string, Arity>([
  ["vec", [3, 3]], ["clamp", [3, 3]], ["abs", [1, 1]], ["min", [2, 2]],
  ["max", [2, 2]], ["remap", [5, 5]], ["osc", [2, 3]], ["pulse", [2, 4]], ["noise", [2, 3]],
]);
const clocks = new Set(["typing", "breath", "idle"]);
const signals = new Set(["mood.energy", "speech.amp", "speech.env", "rail.vel", "rail.vel.smooth", "working.weight"]);

export function inferValueType(value: unknown): ValueType {
  return new ExpressionCheck().read(value).kind;
}

export function checkValue(raw: unknown, ...types: ValueType[]): boolean {
  const check = new ExpressionCheck();
  const { kind } = check.read(raw);
  if (!types.includes(kind)) throw new Error("expected " + types.join(" or ") + ", got " + kind);
  return check.waveform;
}

function checkArity(args: unknown[], [min, max]: Arity): void {
  if (args.length < min || args.length > max) throw new Error("invalid expression arity");
}

function constantValue(kind: ValueType, constant: number[]): Value {
  if (!constant.every(Number.isFinite)) throw new Error("non-finite constant expression");
  return { kind, constant };
}

function arithmeticType(op: string, a: ValueType, b: ValueType): ValueType {
  switch (op) {
    case "add":
      if (a === b && a !== "Point") return a;
      if ((a === "Point" && b === "Vec3") || (a === "Vec3" && b === "Point")) return "Point";
      break;
    case "sub":
      if (a === "Point" && b === "Point") return "Vec3";
      if (a === b || (a === "Point" && b === "Vec3")) return a;
      break;
    case "mul":
      if (a === "Scalar" && b !== "Point") return b;
      if (a === "Vec3" && b === "Scalar") return a;
      break;
    case "lerp":
      if (a === b) return a;
      break;
  }
  throw new Error("incompatible operand types " + a + " and " + b);
}

function foldScalar(op: string, numbers: number[]): number {
  // Each operator has already checked its arity.
  const [x, lo, hi, outLo, outHi] = numbers;
  switch (op) {
    case "clamp": return Math.min(Math.max(x!, lo!), hi!);
    case "abs": return Math.abs(x!);
    case "min": return Math.min(x!, lo!);
    case "max": return Math.max(x!, lo!);
    case "remap": {
      const u = Math.min(Math.max((x! - lo!) / (hi! - lo!), 0), 1);
      return outLo! + (outHi! - outLo!) * u;
    }
    default: throw new Error("unsupported scalar fold: " + op);
  }
}

class ExpressionCheck {
  private nodes = 0;
  waveform = false;

  read(raw: unknown): Value {
    if (++this.nodes > MAX_EXPRESSION_NODES) {
      throw new Error("expression exceeds " + MAX_EXPRESSION_NODES + " nodes");
    }
    if (typeof raw === "number") return constantValue("Scalar", [raw]);
    if (!Array.isArray(raw) || raw.length === 0) throw new Error("expected a number or ValueExpr array");

    const [op, ...args] = raw as unknown[];
    if (typeof op !== "string") {
      if (raw.length !== 3) throw new Error("a Vec3 literal requires three Scalar expressions");
      return this.scalarOp("vec", [op, ...args]);
    }
    try {
      switch (op) {
        case "add": case "sub": case "mul": case "lerp":
          return this.arithmetic(op, args);
        case "x": case "y": case "z": {
          checkArity(args, [1, 1]);
          const { kind, constant } = this.read(args[0]);
          if (kind === "Scalar") throw new Error("expected Vec3 or Point");
          return constant ? { kind: "Scalar", constant: [constant["xyz".indexOf(op)]!] } : { kind: "Scalar" };
        }
        default: {
          const arity = namedArity.get(op);
          return arity ? this.namedOp(op, args, arity) : this.scalarOp(op, args);
        }
      }
    } catch (error) {
      if (!(error instanceof Error)) throw error;
      throw new Error(op + ": " + error.message);
    }
  }

  private arithmetic(op: string, args: unknown[]): Value {
    const size = op === "lerp" ? 3 : 2;
    checkArity(args, [size, size]);
    const a = this.read(args[0]);
    const b = this.read(args[1]);
    const kind = arithmeticType(op, a.kind, b.kind);
    const u = op === "lerp" ? this.scalar(args[2]) : undefined;
    const left = a.constant;
    const right = b.constant;
    if (!left || !right || (u && !u.constant)) return { kind };

    const result: number[] = [];
    for (let i = 0; i < (kind === "Scalar" ? 1 : 3); i++) {
      const x = left[a.kind === "Scalar" ? 0 : i]!;
      const y = right[b.kind === "Scalar" ? 0 : i]!;
      switch (op) {
        case "add": result.push(x + y); break;
        case "sub": result.push(x - y); break;
        case "mul": result.push(x * y); break;
        case "lerp": result.push(x + (y - x) * u!.constant![0]!); break;
      }
    }
    return constantValue(kind, result);
  }

  private namedOp(op: string, args: unknown[], arity: Arity): Value {
    checkArity(args, arity);
    const [name, ...operands] = args;
    if (typeof name !== "string" || !name) throw new Error("expected a non-empty literal name");
    for (const operand of operands) this.scalar(operand);
    switch (op) {
      case "local": return { kind: "Vec3" };
      case "clock":
        if (!clocks.has(name)) throw new Error("unknown clock");
        this.waveform = true;
        return { kind: "Scalar" };
      case "sig":
        if (!signals.has(name)) throw new Error("unknown signal");
        return { kind: "Scalar" };
      default: return { kind: "Point" };
    }
  }

  private scalarOp(op: string, args: unknown[]): Value {
    const arity = scalarArity.get(op);
    if (!arity) throw new Error("unknown ValueExpr operator");
    checkArity(args, arity);
    const constants = args.map((arg) => this.scalar(arg).constant?.[0]);
    if (op === "osc" || op === "pulse" || op === "noise") {
      const duty = constants[2];
      if (op === "pulse" && duty !== undefined && (duty <= 0 || duty >= 1)) {
        throw new Error("duty must be between 0 and 1, exclusive");
      }
      const phase = constants[op === "pulse" ? 3 : 2];
      if (op !== "noise" && phase !== undefined && (phase < 0 || phase > 1)) {
        throw new Error("phase must be between 0 and 1 cycles");
      }
      this.waveform = true;
      return { kind: "Scalar" };
    }
    const kind = op === "vec" ? "Vec3" : "Scalar";
    if (!constants.every((n) => n !== undefined)) return { kind };
    return constantValue(kind, op === "vec" ? constants : [foldScalar(op, constants)]);
  }

  private scalar(raw: unknown): Value {
    const value = this.read(raw);
    if (value.kind !== "Scalar") throw new Error("expected Scalar, got " + value.kind);
    return value;
  }
}
