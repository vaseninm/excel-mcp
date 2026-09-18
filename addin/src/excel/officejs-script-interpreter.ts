import type {
  ArrayExpression,
  AssignmentExpression,
  AwaitExpression,
  BinaryExpression,
  BlockStatement,
  CallExpression,
  Expression,
  ExpressionStatement,
  ForOfStatement,
  Identifier,
  IfStatement,
  Literal,
  LogicalExpression,
  MemberExpression,
  Node,
  ObjectExpression,
  Program,
  Property,
  ReturnStatement,
  Statement,
  UnaryExpression,
  VariableDeclaration,
} from "acorn";
import { parse } from "acorn";
import {
  SCRIPT_UNDEFINED,
  ScriptArrayValue,
  type ScriptHostHandle,
  type ScriptHostRuntime,
  ScriptRecordValue,
  type ScriptValue,
} from "./officejs-script-values";

export const SUPPORTED_OFFICEJS_SCRIPT_NODES = Object.freeze([
  "Program",
  "BlockStatement",
  "VariableDeclaration",
  "VariableDeclarator",
  "ExpressionStatement",
  "IfStatement",
  "ReturnStatement",
  "ForOfStatement",
  "Identifier",
  "Literal",
  "ArrayExpression",
  "ObjectExpression",
  "Property",
  "UnaryExpression",
  "BinaryExpression",
  "LogicalExpression",
  "AssignmentExpression",
  "MemberExpression",
  "CallExpression",
  "AwaitExpression",
] as const);

export type OfficeJsScriptErrorCode =
  | "OFFICEJS_UNSUPPORTED_SYNTAX"
  | "OFFICEJS_POLICY_VIOLATION"
  | "SCRIPT_BUDGET_EXCEEDED"
  | "OFFICEJS_ERROR";

export class OfficeJsScriptError extends Error {
  readonly code: OfficeJsScriptErrorCode;
  readonly offset?: number;

  constructor(code: OfficeJsScriptErrorCode, message: string, offset?: number) {
    super(message);
    this.name = "OfficeJsScriptError";
    this.code = code;
    this.offset = offset;
  }
}

export interface OfficeJsScriptOptions {
  readonly bindings?: Readonly<Record<string, ScriptValue>>;
  readonly host?: ScriptHostRuntime;
  /** Trusted runtime state; never populated from execute_officejs arguments. */
  readonly budget?: OfficeJsScriptBudget;
}

export const OFFICEJS_SCRIPT_BUDGETS = Object.freeze({
  sourceBytes: 64 * 1024,
  astNodes: 10_000,
  astDepth: 64,
  steps: 100_000,
  iterations: 1_000,
  hostCalls: 1_000,
  addressedCells: 10_000,
  localDataBytes: 4 * 1024 * 1024,
  resultBytes: 1024 * 1024,
  deadlineMs: 10_000,
  yieldEverySteps: 1_000,
});

export interface OfficeJsScriptBudgetConfig {
  readonly now?: () => number;
  readonly yieldNow?: () => Promise<void>;
  readonly limits?: Partial<typeof OFFICEJS_SCRIPT_BUDGETS>;
}

/** Shared, fail-closed meter for one interpreter run. */
export class OfficeJsScriptBudget {
  readonly #now: () => number;
  readonly #yieldNow: () => Promise<void>;
  readonly #limits: typeof OFFICEJS_SCRIPT_BUDGETS;
  readonly #deadline: number;
  #steps = 0;
  #iterations = 0;
  #hostCalls = 0;
  #addressedCells = 0;
  #localDataBytes = 0;
  #active = true;

  constructor(config: OfficeJsScriptBudgetConfig = {}) {
    this.#now = config.now ?? monotonicNow;
    this.#yieldNow = config.yieldNow ?? yieldToEventLoop;
    this.#limits = Object.freeze({ ...OFFICEJS_SCRIPT_BUDGETS, ...config.limits });
    this.#deadline = this.#now() + this.#limits.deadlineMs;
  }

  async step(node: Node): Promise<void> {
    this.check(node);
    this.#steps += 1;
    if (this.#steps > this.#limits.steps) this.#exceeded("interpreter step", node);
    if (this.#steps % this.#limits.yieldEverySteps === 0) {
      await this.#yieldNow();
      this.check(node);
    }
  }

  iteration(node: Node): void {
    this.check(node);
    this.#iterations += 1;
    if (this.#iterations > this.#limits.iterations) this.#exceeded("iteration", node);
  }

  hostCall(node: Node): void {
    this.check(node);
    this.#hostCalls += 1;
    if (this.#hostCalls > this.#limits.hostCalls) this.#exceeded("host call", node);
  }

  addressCells(count: number, node: Node): void {
    this.check(node);
    if (!Number.isSafeInteger(count) || count < 0) this.#exceeded("addressed cell", node);
    this.#addressedCells += count;
    if (this.#addressedCells > this.#limits.addressedCells) {
      this.#exceeded("addressed cell", node);
    }
  }

  reserveLocalData(bytes: number, node: Node): void {
    this.check(node);
    if (!Number.isSafeInteger(bytes) || bytes < 0) this.#exceeded("local data", node);
    this.#localDataBytes += bytes;
    if (this.#localDataBytes > this.#limits.localDataBytes) this.#exceeded("local data", node);
  }

  check(node: Node): void {
    if (!this.#active || this.#now() >= this.#deadline) this.#exceeded("deadline", node);
  }

  #exceeded(kind: string, node: Node): never {
    this.#active = false;
    throw scriptError(
      "SCRIPT_BUDGET_EXCEEDED",
      `Office.js script exceeded its ${kind} budget`,
      node,
    );
  }
}

const forbiddenProperties = new Set(["constructor", "prototype", "__proto__"]);
const unaryOperators = new Set(["!", "+", "-"]);
const binaryOperators = new Set([
  "+",
  "-",
  "*",
  "/",
  "%",
  "**",
  "<",
  "<=",
  ">",
  ">=",
  "===",
  "!==",
]);
const assignmentOperators = new Set(["=", "+=", "-=", "*=", "/=", "%=", "**="]);

interface Binding {
  value: ScriptValue;
  readonly mutable: boolean;
}

class Environment {
  readonly #parent?: Environment;
  readonly #bindings = new Map<string, Binding>();

  constructor(parent?: Environment) {
    this.#parent = parent;
  }

  declare(name: string, value: ScriptValue, mutable: boolean, node: Node): void {
    if (this.#bindings.has(name)) {
      throw scriptError("OFFICEJS_ERROR", `Identifier '${name}' is already declared`, node);
    }
    this.#bindings.set(name, { value, mutable });
  }

  read(name: string, node: Node): ScriptValue {
    const binding = this.#bindings.get(name);
    if (binding) return binding.value;
    if (this.#parent) return this.#parent.read(name, node);
    throw scriptError("OFFICEJS_POLICY_VIOLATION", `Global '${name}' is not available`, node);
  }

  assign(name: string, value: ScriptValue, node: Node): void {
    const binding = this.#bindings.get(name);
    if (binding) {
      if (!binding.mutable) {
        throw scriptError("OFFICEJS_ERROR", `Cannot assign to const '${name}'`, node);
      }
      binding.value = value;
      return;
    }
    if (this.#parent) {
      this.#parent.assign(name, value, node);
      return;
    }
    throw scriptError("OFFICEJS_POLICY_VIOLATION", `Global '${name}' is not available`, node);
  }
}

class ReturnSignal {
  readonly value: ScriptValue;

  constructor(value: ScriptValue) {
    this.value = value;
  }
}

interface MemberReference {
  readonly target: ScriptValue;
  readonly property: string;
  readonly node: MemberExpression;
}

interface EvaluationContext {
  readonly host?: ScriptHostRuntime;
  readonly budget: OfficeJsScriptBudget;
}

/** Parses and validates the intentionally small script language. */
export function parseOfficeJsScript(source: string): Program {
  const sourceBytes = new TextEncoder().encode(source).byteLength;
  if (sourceBytes > OFFICEJS_SCRIPT_BUDGETS.sourceBytes) {
    throw new OfficeJsScriptError(
      "SCRIPT_BUDGET_EXCEEDED",
      `Office.js script source exceeds ${OFFICEJS_SCRIPT_BUDGETS.sourceBytes} UTF-8 bytes`,
      0,
    );
  }
  let program: Program;
  try {
    program = parse(source, {
      ecmaVersion: 2024,
      sourceType: "script",
      allowAwaitOutsideFunction: true,
      allowReturnOutsideFunction: true,
    });
  } catch (error) {
    const offset = parserOffset(error);
    if (error instanceof RangeError) {
      throw new OfficeJsScriptError(
        "SCRIPT_BUDGET_EXCEEDED",
        "Office.js script parser depth budget was exceeded",
        offset,
      );
    }
    throw new OfficeJsScriptError(
      "OFFICEJS_UNSUPPORTED_SYNTAX",
      error instanceof Error ? error.message : "The Office.js script could not be parsed",
      offset,
    );
  }
  validateAstBudgets(program);
  validateNode(program);
  return program;
}

/** Executes only validated local language constructs and typed host boundaries. */
export async function executeOfficeJsScript(
  source: string,
  options: OfficeJsScriptOptions = {},
): Promise<ScriptValue> {
  const budget = options.budget ?? new OfficeJsScriptBudget();
  const program = parseOfficeJsScript(source);
  budget.check(program);
  return executeParsedOfficeJsScript(program, { ...options, budget });
}

/** Executes a program that has already passed the complete syntax whitelist. */
export async function executeParsedOfficeJsScript(
  program: Program,
  options: OfficeJsScriptOptions = {},
): Promise<ScriptValue> {
  const budget = options.budget ?? new OfficeJsScriptBudget();
  budget.check(program);
  const environment = new Environment();
  for (const [name, value] of Object.entries(options.bindings ?? {})) {
    budget.reserveLocalData(estimateScriptValueBytes(value), program);
    environment.declare(name, value, false, program);
  }
  try {
    await executeStatements(program.body, environment, { host: options.host, budget });
  } catch (signal) {
    if (signal instanceof ReturnSignal) return signal.value;
    throw signal;
  }
  return SCRIPT_UNDEFINED;
}

function validateNode(node: Node): void {
  switch (node.type) {
    case "Program":
      for (const statement of (node as Program).body) validateNode(statement);
      return;
    case "BlockStatement":
      for (const statement of (node as BlockStatement).body) validateNode(statement);
      return;
    case "VariableDeclaration": {
      const declaration = node as VariableDeclaration;
      if (declaration.kind !== "const" && declaration.kind !== "let") {
        throw unsupported(node, "Only const and let declarations are supported");
      }
      for (const item of declaration.declarations) {
        if (item.id.type !== "Identifier") {
          throw unsupported(item.id, "Destructuring declarations are not supported");
        }
        if (declaration.kind === "const" && !item.init) {
          throw unsupported(item, "A const declaration requires an initializer");
        }
        if (item.init) validateExpression(item.init);
      }
      return;
    }
    case "ExpressionStatement": {
      const expression = (node as ExpressionStatement).expression;
      if (
        expression.type !== "AssignmentExpression" &&
        expression.type !== "CallExpression" &&
        expression.type !== "AwaitExpression"
      ) {
        throw unsupported(expression, "Only assignments and host calls may be statements");
      }
      validateExpression(expression);
      return;
    }
    case "IfStatement": {
      const statement = node as IfStatement;
      validateExpression(statement.test);
      validateNode(statement.consequent);
      if (statement.alternate) validateNode(statement.alternate);
      return;
    }
    case "ReturnStatement": {
      const statement = node as ReturnStatement;
      if (statement.argument) validateExpression(statement.argument);
      return;
    }
    case "ForOfStatement": {
      const statement = node as ForOfStatement;
      if (statement.await) throw unsupported(statement, "for await is not supported");
      if (statement.left.type === "VariableDeclaration") {
        if (
          (statement.left.kind !== "const" && statement.left.kind !== "let") ||
          statement.left.declarations.length !== 1 ||
          statement.left.declarations[0]?.id.type !== "Identifier" ||
          statement.left.declarations[0]?.init
        ) {
          throw unsupported(statement.left, "for...of requires one const/let identifier");
        }
      } else if (statement.left.type !== "Identifier") {
        throw unsupported(statement.left, "for...of assignment requires an identifier");
      }
      validateExpression(statement.right);
      validateNode(statement.body);
      return;
    }
    default:
      throw unsupported(node, `Unsupported syntax node '${node.type}'`);
  }
}

function validateExpression(expression: Expression | Literal): void {
  switch (expression.type) {
    case "Identifier":
      return;
    case "Literal":
      validateLiteral(expression as Literal);
      return;
    case "ArrayExpression": {
      for (const item of (expression as ArrayExpression).elements) {
        if (!item || item.type === "SpreadElement") {
          throw unsupported(expression, "Array holes and spreads are not supported");
        }
        validateExpression(item);
      }
      return;
    }
    case "ObjectExpression":
      validateObjectExpression(expression as ObjectExpression);
      return;
    case "UnaryExpression": {
      const unary = expression as UnaryExpression;
      if (!unaryOperators.has(unary.operator)) {
        throw unsupported(unary, `Unary operator '${unary.operator}' is not supported`);
      }
      validateExpression(unary.argument);
      return;
    }
    case "BinaryExpression": {
      const binary = expression as BinaryExpression;
      if (!binaryOperators.has(binary.operator) || binary.left.type === "PrivateIdentifier") {
        throw unsupported(binary, `Binary operator '${binary.operator}' is not supported`);
      }
      validateExpression(binary.left);
      validateExpression(binary.right);
      return;
    }
    case "LogicalExpression": {
      const logical = expression as LogicalExpression;
      validateExpression(logical.left);
      validateExpression(logical.right);
      return;
    }
    case "AssignmentExpression": {
      const assignment = expression as AssignmentExpression;
      if (!assignmentOperators.has(assignment.operator)) {
        throw unsupported(
          assignment,
          `Assignment operator '${assignment.operator}' is not supported`,
        );
      }
      if (assignment.left.type !== "Identifier" && assignment.left.type !== "MemberExpression") {
        throw unsupported(assignment.left, "Assignment target must be an identifier or member");
      }
      if (assignment.left.type === "MemberExpression") validateMember(assignment.left);
      validateExpression(assignment.right);
      return;
    }
    case "MemberExpression":
      validateMember(expression as MemberExpression);
      return;
    case "CallExpression": {
      const call = expression as CallExpression;
      if (call.optional || call.callee.type !== "MemberExpression") {
        throw unsupported(call, "Only direct member calls are supported");
      }
      validateMember(call.callee);
      for (const argument of call.arguments) {
        if (argument.type === "SpreadElement") {
          throw unsupported(argument, "Spread arguments are not supported");
        }
        validateExpression(argument);
      }
      return;
    }
    case "AwaitExpression": {
      const awaited = expression as AwaitExpression;
      if (awaited.argument.type !== "CallExpression") {
        throw unsupported(awaited, "await is allowed only for a host call");
      }
      validateExpression(awaited.argument);
      return;
    }
    default:
      throw unsupported(expression, `Unsupported expression '${expression.type}'`);
  }
}

function validateObjectExpression(expression: ObjectExpression): void {
  for (const item of expression.properties) {
    if (item.type !== "Property") {
      throw unsupported(item, "Object spread is not supported");
    }
    const property = item as Property;
    if (property.kind !== "init" || property.method || property.computed) {
      throw unsupported(property, "Only simple object properties are supported");
    }
    propertyName(property);
    validateExpression(property.value);
  }
}

function validateMember(member: MemberExpression): void {
  if (
    member.optional ||
    member.object.type === "Super" ||
    member.property.type === "PrivateIdentifier"
  ) {
    throw unsupported(member, "Optional, super, and private member access is not supported");
  }
  validateExpression(member.object);
  if (member.computed) validateExpression(member.property);
  else if (member.property.type !== "Identifier") {
    throw unsupported(member.property, "Member property must be an identifier");
  }
}

function validateLiteral(literal: Literal): void {
  if (literal.regex || literal.bigint !== undefined || literal.value instanceof RegExp) {
    throw unsupported(literal, "Regex and bigint literals are not supported");
  }
  if (
    literal.value !== null &&
    typeof literal.value !== "boolean" &&
    typeof literal.value !== "number" &&
    typeof literal.value !== "string"
  ) {
    throw unsupported(literal, "Literal type is not supported");
  }
  if (typeof literal.value === "number" && !Number.isFinite(literal.value)) {
    throw unsupported(literal, "Non-finite numeric literals are not supported");
  }
}

async function executeStatements(
  statements: readonly (Statement | Node)[],
  environment: Environment,
  context: EvaluationContext,
): Promise<void> {
  for (const statement of statements)
    await executeStatement(statement as Statement, environment, context);
}

async function executeStatement(
  statement: Statement,
  environment: Environment,
  context: EvaluationContext,
): Promise<void> {
  await context.budget.step(statement);
  switch (statement.type) {
    case "BlockStatement":
      await executeStatements(statement.body, new Environment(environment), context);
      return;
    case "VariableDeclaration":
      await executeVariableDeclaration(statement, environment, context);
      return;
    case "ExpressionStatement":
      await evaluateExpression(statement.expression, environment, context, false);
      return;
    case "IfStatement": {
      const condition = await evaluateExpression(statement.test, environment, context, false);
      if (booleanValue(condition, statement.test)) {
        await executeStatement(statement.consequent, environment, context);
      } else if (statement.alternate) {
        await executeStatement(statement.alternate, environment, context);
      }
      return;
    }
    case "ReturnStatement":
      throw new ReturnSignal(
        statement.argument
          ? await evaluateExpression(statement.argument, environment, context, false)
          : SCRIPT_UNDEFINED,
      );
    case "ForOfStatement":
      await executeForOf(statement, environment, context);
      return;
    default:
      throw unsupported(statement, `Unsupported statement '${statement.type}'`);
  }
}

async function executeVariableDeclaration(
  declaration: VariableDeclaration,
  environment: Environment,
  context: EvaluationContext,
): Promise<void> {
  for (const item of declaration.declarations) {
    const identifier = item.id as Identifier;
    const value = item.init
      ? await evaluateExpression(item.init, environment, context, false)
      : SCRIPT_UNDEFINED;
    environment.declare(identifier.name, value, declaration.kind === "let", identifier);
  }
}

async function executeForOf(
  statement: ForOfStatement,
  environment: Environment,
  context: EvaluationContext,
): Promise<void> {
  const iterable = await evaluateExpression(statement.right, environment, context, false);
  if (!(iterable instanceof ScriptArrayValue)) {
    throw scriptError("OFFICEJS_ERROR", "for...of requires a local array", statement.right);
  }
  for (const value of [...iterable.items]) {
    context.budget.iteration(statement);
    const iteration = new Environment(environment);
    if (statement.left.type === "VariableDeclaration") {
      const declaration = statement.left.declarations[0];
      const identifier = declaration?.id as Identifier;
      iteration.declare(identifier.name, value, statement.left.kind === "let", identifier);
    } else {
      const identifier = statement.left as Identifier;
      environment.assign(identifier.name, value, identifier);
    }
    await executeStatement(statement.body, iteration, context);
  }
}

async function evaluateExpression(
  expression: Expression | Literal,
  environment: Environment,
  context: EvaluationContext,
  awaited: boolean,
): Promise<ScriptValue> {
  await context.budget.step(expression);
  switch (expression.type) {
    case "Identifier":
      return environment.read((expression as Identifier).name, expression);
    case "Literal": {
      const value = (expression as Literal).value as null | boolean | number | string;
      if (typeof value === "string") {
        context.budget.reserveLocalData(utf8Bytes(value), expression);
      }
      return value;
    }
    case "ArrayExpression": {
      context.budget.reserveLocalData(
        32 + (expression as ArrayExpression).elements.length * 8,
        expression,
      );
      const items: ScriptValue[] = [];
      for (const item of (expression as ArrayExpression).elements) {
        items.push(await evaluateExpression(item as Expression, environment, context, false));
      }
      return new ScriptArrayValue(items);
    }
    case "ObjectExpression": {
      const properties = (expression as ObjectExpression).properties;
      context.budget.reserveLocalData(
        48 +
          properties.reduce(
            (total, item) => total + 16 + utf8Bytes(propertyName(item as Property)),
            0,
          ),
        expression,
      );
      const entries: Array<readonly [string, ScriptValue]> = [];
      for (const item of properties) {
        const property = item as Property;
        entries.push([
          propertyName(property),
          await evaluateExpression(property.value, environment, context, false),
        ]);
      }
      return new ScriptRecordValue(entries);
    }
    case "UnaryExpression":
      return evaluateUnary(expression as UnaryExpression, environment, context);
    case "BinaryExpression":
      return evaluateBinary(expression as BinaryExpression, environment, context);
    case "LogicalExpression":
      return evaluateLogical(expression as LogicalExpression, environment, context);
    case "AssignmentExpression":
      return evaluateAssignment(expression as AssignmentExpression, environment, context);
    case "MemberExpression": {
      const reference = await resolveMember(expression as MemberExpression, environment, context);
      return readMember(reference, context);
    }
    case "CallExpression":
      return evaluateCall(expression as CallExpression, environment, context, awaited);
    case "AwaitExpression":
      return evaluateExpression(
        (expression as AwaitExpression).argument,
        environment,
        context,
        true,
      );
    default:
      throw unsupported(expression, `Unsupported expression '${expression.type}'`);
  }
}

async function evaluateUnary(
  expression: UnaryExpression,
  environment: Environment,
  context: EvaluationContext,
): Promise<ScriptValue> {
  const value = await evaluateExpression(expression.argument, environment, context, false);
  switch (expression.operator) {
    case "!":
      return !booleanValue(value, expression.argument);
    case "+":
      return numberValue(value, expression.argument);
    case "-":
      return finiteNumber(-numberValue(value, expression.argument), expression);
    default:
      throw unsupported(expression, `Unary operator '${expression.operator}' is not supported`);
  }
}

async function evaluateBinary(
  expression: BinaryExpression,
  environment: Environment,
  context: EvaluationContext,
): Promise<ScriptValue> {
  const left = await evaluateExpression(expression.left as Expression, environment, context, false);
  const right = await evaluateExpression(expression.right, environment, context, false);
  if (expression.operator === "+" && typeof left === "string" && typeof right === "string") {
    context.budget.reserveLocalData(utf8Bytes(left) + utf8Bytes(right), expression);
  }
  return applyBinary(expression.operator, left, right, expression);
}

function applyBinary(
  operator: string,
  left: ScriptValue,
  right: ScriptValue,
  node: Node,
): ScriptValue {
  if (operator === "===") return left === right;
  if (operator === "!==") return left !== right;
  if (operator === "+" && typeof left === "string" && typeof right === "string") {
    return left + right;
  }
  if (["<", "<=", ">", ">="].includes(operator)) {
    if (typeof left === "number" && typeof right === "number") {
      if (operator === "<") return left < right;
      if (operator === "<=") return left <= right;
      if (operator === ">") return left > right;
      return left >= right;
    }
    if (typeof left === "string" && typeof right === "string") {
      if (operator === "<") return left < right;
      if (operator === "<=") return left <= right;
      if (operator === ">") return left > right;
      return left >= right;
    }
    throw scriptError("OFFICEJS_ERROR", `Operator '${operator}' requires matching scalars`, node);
  }
  const first = numberValue(left, node);
  const second = numberValue(right, node);
  switch (operator) {
    case "+":
      return finiteNumber(first + second, node);
    case "-":
      return finiteNumber(first - second, node);
    case "*":
      return finiteNumber(first * second, node);
    case "/":
      return finiteNumber(first / second, node);
    case "%":
      return finiteNumber(first % second, node);
    case "**":
      return finiteNumber(first ** second, node);
    default:
      throw unsupported(node, `Binary operator '${operator}' is not supported`);
  }
}

async function evaluateLogical(
  expression: LogicalExpression,
  environment: Environment,
  context: EvaluationContext,
): Promise<ScriptValue> {
  const left = await evaluateExpression(expression.left, environment, context, false);
  if (expression.operator === "??") {
    return left === null || left === SCRIPT_UNDEFINED
      ? evaluateExpression(expression.right, environment, context, false)
      : left;
  }
  const condition = booleanValue(left, expression.left);
  if (expression.operator === "&&") {
    return condition ? evaluateExpression(expression.right, environment, context, false) : false;
  }
  return condition ? true : evaluateExpression(expression.right, environment, context, false);
}

async function evaluateAssignment(
  expression: AssignmentExpression,
  environment: Environment,
  context: EvaluationContext,
): Promise<ScriptValue> {
  const right = await evaluateExpression(expression.right, environment, context, false);
  if (expression.left.type === "Identifier") {
    const identifier = expression.left as Identifier;
    const value =
      expression.operator === "="
        ? right
        : applyBinary(
            expression.operator.slice(0, -1),
            environment.read(identifier.name, identifier),
            right,
            expression,
          );
    environment.assign(identifier.name, value, identifier);
    return value;
  }
  const reference = await resolveMember(expression.left as MemberExpression, environment, context);
  const value =
    expression.operator === "="
      ? right
      : applyBinary(
          expression.operator.slice(0, -1),
          readMember(reference, context),
          right,
          expression,
        );
  writeMember(reference, value, context);
  return value;
}

async function evaluateCall(
  expression: CallExpression,
  environment: Environment,
  context: EvaluationContext,
  awaited: boolean,
): Promise<ScriptValue> {
  const reference = await resolveMember(
    expression.callee as MemberExpression,
    environment,
    context,
  );
  const host = requiredHost(reference.target, context, expression);
  const args: ScriptValue[] = [];
  for (const argument of expression.arguments) {
    args.push(await evaluateExpression(argument as Expression, environment, context, false));
  }
  context.budget.hostCall(expression);
  chargeKnownCallCells(reference, args, context);
  const invocation = host.prepareCall(
    reference.target as ScriptHostHandle,
    reference.property,
    args,
  );
  if (invocation.kind === "awaitable" && !awaited) {
    throw scriptError(
      "OFFICEJS_UNSUPPORTED_SYNTAX",
      `Asynchronous host call '${reference.property}' must be awaited`,
      expression,
    );
  }
  const value = await invocation.invoke();
  if (invocation.kind === "awaitable") context.budget.check(expression);
  context.budget.reserveLocalData(estimateScriptValueBytes(value), expression);
  return value;
}

async function resolveMember(
  expression: MemberExpression,
  environment: Environment,
  context: EvaluationContext,
): Promise<MemberReference> {
  const target = await evaluateExpression(
    expression.object as Expression,
    environment,
    context,
    false,
  );
  const property = expression.computed
    ? memberKey(
        await evaluateExpression(expression.property as Expression, environment, context, false),
        expression.property,
      )
    : (expression.property as Identifier).name;
  if (forbiddenProperties.has(property)) {
    throw scriptError(
      "OFFICEJS_POLICY_VIOLATION",
      `Property '${property}' is forbidden`,
      expression.property,
    );
  }
  return { target, property, node: expression };
}

function readMember(reference: MemberReference, context: EvaluationContext): ScriptValue {
  if (reference.target instanceof ScriptRecordValue) {
    return reference.target.fields.get(reference.property) ?? SCRIPT_UNDEFINED;
  }
  if (reference.target instanceof ScriptArrayValue) {
    if (reference.property === "length") return reference.target.items.length;
    const index = arrayIndex(reference.property, reference.node);
    return reference.target.items[index] ?? SCRIPT_UNDEFINED;
  }
  if (typeof reference.target === "string" && reference.property === "length") {
    return reference.target.length;
  }
  const host = requiredHost(reference.target, context, reference.node);
  context.budget.hostCall(reference.node);
  const value = host.get(reference.target as ScriptHostHandle, reference.property);
  chargeMatrixCells(value, reference.node, context);
  context.budget.reserveLocalData(estimateScriptValueBytes(value), reference.node);
  return value;
}

function writeMember(
  reference: MemberReference,
  value: ScriptValue,
  context: EvaluationContext,
): void {
  if (reference.target instanceof ScriptRecordValue) {
    if (!reference.target.fields.has(reference.property)) {
      context.budget.reserveLocalData(16 + utf8Bytes(reference.property), reference.node);
    }
    reference.target.fields.set(reference.property, value);
    return;
  }
  if (reference.target instanceof ScriptArrayValue) {
    if (reference.property === "length") {
      throw scriptError("OFFICEJS_ERROR", "Array length is read-only", reference.node);
    }
    const index = arrayIndex(reference.property, reference.node);
    if (index >= reference.target.items.length) {
      throw scriptError("OFFICEJS_ERROR", "Array assignment cannot create holes", reference.node);
    }
    reference.target.items[index] = value;
    return;
  }
  const host = requiredHost(reference.target, context, reference.node);
  context.budget.hostCall(reference.node);
  chargeMatrixCells(value, reference.node, context);
  host.set(reference.target as ScriptHostHandle, reference.property, value);
}

function requiredHost(
  value: ScriptValue,
  context: EvaluationContext,
  node: Node,
): ScriptHostRuntime {
  if (!context.host?.isHandle(value)) {
    throw scriptError("OFFICEJS_POLICY_VIOLATION", "Value is not an allowed host handle", node);
  }
  return context.host;
}

function memberKey(value: ScriptValue, node: Node): string {
  if (typeof value === "string") return value;
  if (typeof value === "number" && Number.isSafeInteger(value) && value >= 0) return String(value);
  throw scriptError("OFFICEJS_ERROR", "Computed property key must be a string or integer", node);
}

function arrayIndex(property: string, node: Node): number {
  if (!/^(?:0|[1-9][0-9]*)$/.test(property)) {
    throw scriptError(
      "OFFICEJS_POLICY_VIOLATION",
      `Array property '${property}' is not allowed`,
      node,
    );
  }
  const index = Number(property);
  if (!Number.isSafeInteger(index)) {
    throw scriptError("OFFICEJS_ERROR", "Array index is out of range", node);
  }
  return index;
}

function propertyName(property: Property): string {
  if (property.key.type === "Identifier") return property.key.name;
  if (property.key.type === "Literal") {
    const value = property.key.value;
    if (typeof value === "string" || typeof value === "number") return String(value);
  }
  throw unsupported(property.key, "Object property name must be an identifier or scalar literal");
}

function booleanValue(value: ScriptValue, node: Node): boolean {
  if (typeof value !== "boolean") {
    throw scriptError("OFFICEJS_ERROR", "Logical condition must be boolean", node);
  }
  return value;
}

function numberValue(value: ScriptValue, node: Node): number {
  if (typeof value !== "number") {
    throw scriptError("OFFICEJS_ERROR", "Arithmetic operand must be a number", node);
  }
  return value;
}

function finiteNumber(value: number, node: Node): number {
  if (!Number.isFinite(value)) {
    throw scriptError("OFFICEJS_ERROR", "Arithmetic result must be finite", node);
  }
  return value;
}

function unsupported(node: Node, message: string): OfficeJsScriptError {
  return scriptError("OFFICEJS_UNSUPPORTED_SYNTAX", message, node);
}

function scriptError(
  code: OfficeJsScriptErrorCode,
  message: string,
  node: Node,
): OfficeJsScriptError {
  return new OfficeJsScriptError(code, message, node.start);
}

function parserOffset(error: unknown): number | undefined {
  if (typeof error !== "object" || error === null || !("pos" in error)) return undefined;
  return typeof error.pos === "number" ? error.pos : undefined;
}

function validateAstBudgets(program: Program): void {
  const stack: Array<{ node: Node; depth: number }> = [{ node: program, depth: 1 }];
  let nodes = 0;
  while (stack.length > 0) {
    const current = stack.pop();
    if (!current) break;
    nodes += 1;
    if (nodes > OFFICEJS_SCRIPT_BUDGETS.astNodes) {
      throw scriptError(
        "SCRIPT_BUDGET_EXCEEDED",
        "Office.js script AST node budget exceeded",
        current.node,
      );
    }
    if (current.depth > OFFICEJS_SCRIPT_BUDGETS.astDepth) {
      throw scriptError(
        "SCRIPT_BUDGET_EXCEEDED",
        "Office.js script AST depth budget exceeded",
        current.node,
      );
    }
    for (const value of Object.values(current.node)) {
      if (Array.isArray(value)) {
        for (let index = value.length - 1; index >= 0; index -= 1) {
          const child = value[index];
          if (isAstNode(child)) stack.push({ node: child, depth: current.depth + 1 });
        }
      } else if (isAstNode(value)) {
        stack.push({ node: value, depth: current.depth + 1 });
      }
    }
  }
}

function isAstNode(value: unknown): value is Node {
  return (
    typeof value === "object" &&
    value !== null &&
    typeof (value as { type?: unknown }).type === "string" &&
    typeof (value as { start?: unknown }).start === "number"
  );
}

function estimateScriptValueBytes(value: ScriptValue): number {
  const stack: ScriptValue[] = [value];
  const seen = new Set<ScriptArrayValue | ScriptRecordValue>();
  let bytes = 0;
  while (stack.length > 0) {
    const item = stack.pop();
    if (item === undefined || item === null) continue;
    if (typeof item === "string") {
      bytes += utf8Bytes(item);
      continue;
    }
    if (typeof item === "number" || typeof item === "boolean") continue;
    if (item.kind === "undefined" || item.kind === "host") continue;
    if (seen.has(item)) continue;
    seen.add(item);
    if (item instanceof ScriptArrayValue) {
      bytes += 32 + item.items.length * 8;
      stack.push(...item.items);
      continue;
    }
    bytes += 48 + item.fields.size * 16;
    for (const [key, child] of item.fields) {
      bytes += utf8Bytes(key);
      stack.push(child);
    }
  }
  return bytes;
}

function chargeMatrixCells(value: ScriptValue, node: Node, context: EvaluationContext): void {
  if (!(value instanceof ScriptArrayValue)) return;
  let cells = 0;
  for (const row of value.items) {
    if (!(row instanceof ScriptArrayValue)) return;
    cells += row.items.length;
  }
  context.budget.addressCells(cells, node);
}

function chargeKnownCallCells(
  reference: MemberReference,
  args: readonly ScriptValue[],
  context: EvaluationContext,
): void {
  if (
    typeof reference.target !== "object" ||
    reference.target === null ||
    !("type" in reference.target) ||
    reference.target.type !== "worksheet" ||
    reference.property !== "getRange" ||
    typeof args[0] !== "string"
  ) {
    return;
  }
  const cells = a1CellCount(args[0]);
  if (cells !== undefined) context.budget.addressCells(cells, reference.node);
}

function a1CellCount(address: string): number | undefined {
  const parts = address.split(":");
  if (parts.length < 1 || parts.length > 2 || !parts[0]) return undefined;
  const first = a1Coordinates(parts[0]);
  const last = a1Coordinates(parts[1] ?? parts[0]);
  if (!first || !last) return undefined;
  return (Math.abs(first.row - last.row) + 1) * (Math.abs(first.column - last.column) + 1);
}

function a1Coordinates(address: string): { row: number; column: number } | undefined {
  const match = /^\$?([A-Za-z]{1,3})\$?([1-9][0-9]{0,6})$/.exec(address);
  if (!match?.[1] || !match[2]) return undefined;
  let column = 0;
  for (const character of match[1].toUpperCase()) {
    column = column * 26 + character.charCodeAt(0) - 64;
  }
  const row = Number(match[2]);
  if (column < 1 || column > 16_384 || row < 1 || row > 1_048_576) return undefined;
  return { row, column };
}

function utf8Bytes(value: string): number {
  return new TextEncoder().encode(value).byteLength;
}

function monotonicNow(): number {
  return globalThis.performance?.now() ?? Date.now();
}

function yieldToEventLoop(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}
