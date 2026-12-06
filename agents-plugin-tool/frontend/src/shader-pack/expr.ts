import { PACK_LIMITS } from "./manifest-types.ts";

// A two-word instruction: opcode, then a literal or an identifier-table index.
const OP = {
  literal: 0, load: 1, neg: 2, not: 3, abs: 4,
  add: 5, sub: 6, mul: 7, div: 8, eq: 9, ne: 10,
  lt: 11, gt: 12, le: 13, ge: 14, and: 15, or: 16, min: 17, max: 18,
} as const;
const BINARY: Readonly<Record<string, number>> = {
  "+": OP.add, "-": OP.sub, "*": OP.mul, "/": OP.div,
  "==": OP.eq, "!=": OP.ne, "<": OP.lt, ">": OP.gt, "<=": OP.le, ">=": OP.ge,
  "&&": OP.and, "||": OP.or,
};
const SPACE = /[\u0009-\u000d\u0020\u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]/u;
const letter = (c: string): boolean => /^[A-Za-z_]$/.test(c);
const digit = (c: string): boolean => /^[0-9]$/.test(c);

export interface ParsedExpression {
  /** Source order, including repeated identifiers; function names are excluded. */
  readonly identifiers: readonly string[];
  readonly instructions: readonly number[];
}

class Parser {
  source: string;
  pos = 0;
  token = "";
  kind = "";
  identifiers: string[] = [];
  instructions: number[] = [];

  constructor(source: string) { this.source = source; }

  fail(message: string): never {
    const byte = new TextEncoder().encode(this.source.slice(0, this.pos)).length;
    throw new SyntaxError(message + " at byte " + byte);
  }

  next(): void {
    this.token = this.kind = "";
    while (this.pos < this.source.length && SPACE.test(this.source[this.pos]!)) this.pos++;
    if (this.pos === this.source.length) return;
    const start = this.pos, c = this.source[this.pos]!;
    if (letter(c)) {
      this.pos++;
      while (letter(this.source[this.pos] ?? "") || digit(this.source[this.pos] ?? "")) this.pos++;
      this.kind = "ident";
    } else if (digit(c) || c === ".") {
      let digits = 0;
      while (digit(this.source[this.pos] ?? "")) { this.pos++; digits++; }
      if (this.source[this.pos] === ".") {
        this.pos++;
        while (digit(this.source[this.pos] ?? "")) { this.pos++; digits++; }
      }
      if (!digits) this.fail("expected decimal number");
      if (this.source[this.pos] === "e" || this.source[this.pos] === "E") {
        this.pos++;
        if (this.source[this.pos] === "+" || this.source[this.pos] === "-") this.pos++;
        const exponent = this.pos;
        while (digit(this.source[this.pos] ?? "")) this.pos++;
        if (exponent === this.pos) this.fail("expected exponent");
      }
      this.kind = "number";
    } else {
      this.pos++;
      const two = this.source.slice(start, this.pos + 1);
      if (["||", "&&", "==", "!=", "<=", ">="].includes(two)) this.pos++;
      else if (!"()+-*/!,<>".includes(c)) this.fail("invalid character");
    }
    this.token = this.source.slice(start, this.pos);
  }

  take(token: string): boolean {
    if (this.token !== token) return false;
    this.next();
    return true;
  }

  emit(op: number, operand = 0): void { this.instructions.push(op, operand); }

  binary(level: number, operators: readonly string[]): void {
    this.level(level);
    while (operators.includes(this.token)) {
      const op = BINARY[this.token]!;
      this.next();
      this.level(level);
      this.emit(op);
    }
  }

  level(level: number): void {
    switch (level) {
      case 0: this.binary(1, ["||"]); break;
      case 1: this.binary(2, ["&&"]); break;
      case 2:
        this.level(3);
        if (["==", "!=", "<", ">", "<=", ">="].includes(this.token)) {
          const op = BINARY[this.token]!;
          this.next();
          this.level(3);
          this.emit(op);
        }
        break;
      case 3: this.binary(4, ["+", "-"]); break;
      case 4: this.binary(5, ["*", "/"]); break;
      default: this.unary();
    }
  }

  unary(): void {
    if (this.token === "!" || this.token === "-") {
      const op = this.token === "!" ? OP.not : OP.neg;
      this.next();
      this.unary();
      this.emit(op);
      return;
    }
    if (this.take("(")) {
      this.level(0);
      if (!this.take(")")) this.fail("expected closing parenthesis");
      return;
    }
    if (this.kind === "number") {
      this.emit(OP.literal, Number(this.token));
      this.next();
      return;
    }
    if (this.kind !== "ident") this.fail("expected expression");
    const name = this.token;
    this.next();
    if (!this.take("(")) {
      this.emit(OP.load, this.identifiers.length);
      this.identifiers.push(name);
      return;
    }
    const arity = name === "abs" ? 1 : name === "min" || name === "max" ? 2 : 0;
    if (!arity) this.fail("unknown function " + name);
    let count = 1;
    this.level(0);
    while (this.take(",")) { count++; this.level(0); }
    if (!this.take(")")) this.fail("expected closing parenthesis");
    if (count !== arity) this.fail("wrong function argument count");
    this.emit(name === "abs" ? OP.abs : name === "min" ? OP.min : OP.max);
  }
}

/** Parses the Go-compatible grammar. Supply a namespace to also refuse unknown names. */
export function parseExpression(source: string, identifiers?: ReadonlySet<string>): ParsedExpression {
  if ([...source].length > PACK_LIMITS.maxExprLength) {
    throw new SyntaxError("expression exceeds " + PACK_LIMITS.maxExprLength + " characters");
  }
  const parser = new Parser(source);
  parser.next();
  parser.level(0);
  if (parser.token !== "") parser.fail("unexpected token");
  if (identifiers) for (const name of parser.identifiers) {
    if (!identifiers.has(name)) throw new SyntaxError("unknown or unavailable identifier: " + name);
  }
  return { identifiers: parser.identifiers, instructions: parser.instructions };
}

export interface CompiledExpression {
  readonly instructions: Float64Array;
  /** Private evaluation workspace; reuse the program sequentially, never across concurrent evaluations. */
  readonly stack: Float64Array;
  readonly slotCount: number;
}

/** Resolves every identifier to a slot once. No source parsing or name lookup occurs during evaluation. */
export function compileExpression(source: string, slots: ReadonlyMap<string, number>): CompiledExpression {
  const parsed = parseExpression(source, new Set(slots.keys()));
  const instructions = new Float64Array(parsed.instructions);
  let slotCount = 0;
  for (let i = 0; i < instructions.length; i += 2) {
    if (instructions[i] !== OP.load) continue;
    const slot = slots.get(parsed.identifiers[instructions[i + 1]!]!)!;
    if (!Number.isSafeInteger(slot) || slot < 0) throw new RangeError("invalid expression slot");
    instructions[i + 1] = slot;
    slotCount = Math.max(slotCount, slot + 1);
  }
  return { instructions, stack: new Float64Array(instructions.length / 2), slotCount };
}

/** Allocation-free RPN interpreter. NaN values normalize to zero at every instruction. */
export function evaluateExpression(program: CompiledExpression, values: Float64Array): number {
  if (values.length < program.slotCount) throw new RangeError("expression slot table is too short");
  const code = program.instructions, stack = program.stack;
  let top = 0;
  for (let i = 0; i < code.length; i += 2) {
    const op = code[i]!, operand = code[i + 1]!;
    let result: number;
    if (op === OP.literal || op === OP.load) {
      result = op === OP.literal ? operand : values[operand]!;
    } else if (op <= OP.abs) {
      const a = stack[--top]!;
      result = op === OP.neg ? -a : op === OP.not ? Number(a === 0) : Math.abs(a);
    } else {
      const b = stack[--top]!, a = stack[--top]!;
      switch (op) {
        case OP.add: result = a + b; break;
        case OP.sub: result = a - b; break;
        case OP.mul: result = a * b; break;
        case OP.div: result = b === 0 ? 0 : a / b; break;
        case OP.eq: result = Number(a === b); break;
        case OP.ne: result = Number(a !== b); break;
        case OP.lt: result = Number(a < b); break;
        case OP.gt: result = Number(a > b); break;
        case OP.le: result = Number(a <= b); break;
        case OP.ge: result = Number(a >= b); break;
        case OP.and: result = Number(a !== 0 && b !== 0); break;
        case OP.or: result = Number(a !== 0 || b !== 0); break;
        case OP.min: result = Math.min(a, b); break;
        default: result = Math.max(a, b);
      }
    }
    stack[top++] = Number.isNaN(result) ? 0 : result;
  }
  return stack[0]!;
}
