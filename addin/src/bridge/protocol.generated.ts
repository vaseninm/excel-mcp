/* This file is generated from shared/schemas/protocol.json. Do not edit it directly. */

/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "identifier".
 */
export type Identifier = string;
/**
 * Opaque stable identifier returned by Office.js. Its host-defined representation is preserved verbatim.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "office_object_id".
 */
export type OfficeObjectId = string;
/**
 * Opaque token. Validating shape does not validate signature, binding, readiness, or expiry.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "token".
 */
export type Token = string;
/**
 * Version1.0.0 initially; unknown major versions are rejected.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "version".
 */
export type Version = string;
/**
 * Operation kinds with a versioned recovery contract. Runtime capability gates still decide whether a kind may claim restore support.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "recovery_operation_kind".
 */
export type RecoveryOperationKind = "set_range" | "delete_sheet" | "delete_rows" | "delete_columns";
/**
 * Relay-issued workbook session identity. A new registration returns the only copy of the resume credential; a resumed registration reuses the credential the Add-in already holds and never reissues it.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "session_registration_result".
 */
export type SessionRegistrationResult = {
  [k: string]: unknown | undefined;
};
/**
 * Unqualified A1 cell. Excel grid bounds are checked by the range adapter.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "cell".
 */
export type Cell = string;
/**
 * Unqualified rectangular A1 address; geometry and grid bounds require semantic validation.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "range".
 */
export type Range = string;
/**
 * Inert snapshot cell. Formula text is data and is never evaluated on the snapshot sheet.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "typed_snapshot_cell".
 */
export type TypedSnapshotCell =
  | {
      kind: "blank";
    }
  | {
      kind: "string";
      value: string;
    }
  | {
      kind: "number";
      value: number;
    }
  | {
      kind: "boolean";
      value: boolean;
    }
  | {
      kind: "formula";
      formula: string;
    };
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "snapshot_border_edge".
 */
export type SnapshotBorderEdge =
  "top" | "bottom" | "left" | "right" | "inside_horizontal" | "inside_vertical" | "diagonal_down" | "diagonal_up";
/**
 * A1 source, optionally sheet-qualified; never an external workbook/file reference. Adapter resolves geometry.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "source_range".
 */
export type SourceRange = string;
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "scalar".
 */
export type Scalar = string | number | boolean | null;
/**
 * @minItems 1
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "values".
 */
export type Values = [[Scalar, ...Scalar[]], ...[Scalar, ...Scalar[]][]];
/**
 * @minItems 1
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "formulas".
 */
export type Formulas = [[string | null, ...(string | null)[]], ...[string | null, ...(string | null)[]][]];
/**
 * @minItems 1
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "number_formats".
 */
export type NumberFormats = [[string, ...string[]], ...[string, ...string[]][]];
/**
 * @minItems 1
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "include".
 */
export type Include = [
  "values" | "formulas" | "number_formats" | "formatting",
  ...("values" | "formulas" | "number_formats" | "formatting")[]
];
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "border".
 */
export type Border = Border1 & {
  edge: "top" | "bottom" | "left" | "right" | "inside_horizontal" | "inside_vertical" | "diagonal_down" | "diagonal_up";
  style?: "none" | "continuous" | "dash" | "dash_dot" | "dash_dot_dot" | "dot" | "double" | "slant_dash_dot";
  color?: string;
  weight?: "hairline" | "thin" | "medium" | "thick";
};
export type Border1 = {
  [k: string]: unknown | undefined;
};
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "format".
 */
export type Format = {
  [k: string]: unknown | undefined;
} & {
  font?: Font;
  fill?: string;
  number_format?: string;
  horizontal_alignment?:
    "general" | "left" | "center" | "right" | "fill" | "justify" | "center_across_selection" | "distributed";
  vertical_alignment?: "top" | "center" | "bottom" | "justify" | "distributed";
  wrap_text?: boolean;
  /**
   * @minItems 1
   */
  borders?: [Border, ...Border[]];
  row_height?: number;
  column_width?: number;
  autofit_rows?: true;
  autofit_columns?: true;
};
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "recovery".
 */
export type Recovery = {
  [k: string]: unknown | undefined;
} & {
  state: "unavailable" | "pending" | "ready" | "blocked" | "restored";
  snapshot_id?: Identifier;
  restore_token?: Token;
  reason?: string;
};
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "execution_state".
 */
export type ExecutionState = "not_started" | "running" | "succeeded" | "failed" | "unknown";
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "mutation_outcome".
 */
export type MutationOutcome = "not_applied" | "applied" | "unknown";
/**
 * Read a rectangular range; repeat original bound parameters with cursor. Limits configured on host; cursor is opaque, never a snapshot.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_get_range".
 */
export type ToolGetRange = {
  [k: string]: unknown | undefined;
} & {
  session?: Identifier;
  sheet: string;
  range: Range;
  include?: Include;
  representation?: "json" | "csv";
  cursor?: Token;
};
/**
 * Write supplied properties. Matrices must match the target independently; null formula slots select the corresponding value path and therefore require a values matrix. Formulas use native formulas API; literal strings in values remain literal. Requires operation id even when force is false: writes of at most 10000 cells execute when snapshot validation succeeds, while larger targets and unsupported snapshot states preview unless force is true.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_set_range".
 */
export type ToolSetRange = {
  [k: string]: unknown | undefined;
} & ToolSetRange1 & {
    session?: Identifier;
    operation_id: Identifier;
    /**
     * Confirms a large overwrite or a previewed write whose source state cannot be snapshotted; the latter executes without rollback.
     */
    force?: boolean;
    sheet: string;
    range: Range;
    values?: Values;
    formulas?: Formulas;
    number_formats?: NumberFormats;
    format?: Format;
  };
export type ToolSetRange1 = {
  [k: string]: unknown | undefined;
};
/**
 * Modify an explicitly named sheet. Delete without force is preview; other actions execute.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_modify_sheet".
 */
export type ToolModifySheet = {
  [k: string]: unknown | undefined;
} & {
  session?: Identifier;
  operation_id?: Identifier;
  force?: boolean;
  action: "create" | "rename" | "delete" | "activate" | "hide" | "unhide";
  name: string;
  new_name?: string;
  activate?: boolean;
};
/**
 * Native row/column and view operations. Row/column actions use starting row/column plus count. freeze_panes uses the first unfrozen cell via range.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_modify_structure".
 */
export type ToolModifyStructure = {
  [k: string]: unknown | undefined;
} & {
  session?: Identifier;
  operation_id?: Identifier;
  force?: boolean;
  action:
    | "insert_rows"
    | "delete_rows"
    | "insert_columns"
    | "delete_columns"
    | "hide_rows"
    | "unhide_rows"
    | "hide_columns"
    | "unhide_columns"
    | "set_row_height"
    | "set_column_width"
    | "autofit_rows"
    | "autofit_columns"
    | "freeze_panes"
    | "unfreeze_panes"
    | "merge"
    | "unmerge";
  sheet: string;
  row?: number;
  column?: string;
  count?: number;
  height?: number;
  width?: number;
  range?: Range;
};
/**
 * Operate on a supported object capability. Conditional formats return a native ID in affected_object; use it as name for update/delete. Data validation returns its qualified range as affected_object; use it as name for update/delete. Chart update handles source/type/title/position/size. Pivot create uses range as its unqualified single-cell destination; pivot source update may return API_NOT_SUPPORTED when the current Office.js host exposes no replacement API. Availability and type-specific rule settings are validated by the adapter before execution.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_modify_object".
 */
export type ToolModifyObject = {
  [k: string]: unknown | undefined;
} & {
  session?: Identifier;
  operation_id?: Identifier;
  force?: boolean;
  object_type: "table" | "chart" | "pivot_table" | "named_range" | "conditional_format" | "data_validation";
  action: "list" | "create" | "update" | "delete" | "inspect" | "refresh";
  sheet: string;
  name?: string;
  source_range?: SourceRange;
  range?: Range;
  /**
   * Office.js ChartType name. Matching is case-insensitive and ignores spaces, hyphens, and underscores; common aliases include line, column, bar, scatter, and donut.
   */
  chart_type?: string;
  title?: string;
  left?: number;
  top?: number;
  width?: number;
  height?: number;
  has_headers?: boolean;
  formula?: string;
  rule?: ObjectRule;
  format?: Format;
};
/**
 * Bounded workbook search; continuation must preserve query/type/scope.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_find".
 */
export type ToolFind = {
  [k: string]: unknown | undefined;
} & {
  session?: Identifier;
  type: "value" | "formula" | "sheet" | "named_range" | "table" | "chart" | "format" | "error";
  query: string;
  scope?: "workbook" | "sheet";
  sheet?: string;
  cursor?: Token;
};
/**
 * Capability-aware result for one direction of the direct formula dependency graph.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "formula_dependency".
 */
export type FormulaDependency =
  | {
      status: "available";
      scope: "direct";
      /**
       * @minItems 1
       */
      ranges: [string, ...string[]];
    }
  | {
      status: "none";
      scope: "direct";
      /**
       * @maxItems 0
       */
      ranges: [];
    }
  | {
      status: "unsupported";
      scope: "direct";
      limitation: FormulaDependencyLimitation;
    }
  | {
      status: "error";
      scope: "direct";
      error: FormulaDependencyError;
    };
/**
 * Restricted Office.js fallback. Default preview never runs code. Execution requires force=true, operation_id and bound confirmation_token. Budgets:64KiB UTF-8 source,10000AST nodes/depth64,100000steps,1000iterations/hostcalls,10000cells,4MiB local data,1MiB result and10s deadline; arguments cannot disable budgets.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_execute_officejs".
 */
export type ToolExecuteOfficejs = {
  [k: string]: unknown | undefined;
} & {
  session?: Identifier;
  operation_id?: Identifier;
  force?: boolean;
  code: string;
  confirmation_token?: Token;
};
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "command".
 */
export type Command = {
  [k: string]: unknown | undefined;
} & {
  version: Version;
  id: Identifier;
  session: Identifier;
  tool:
    | "get_workbook_context"
    | "get_selection"
    | "get_range"
    | "set_range"
    | "delete_rows"
    | "set_data_validation"
    | "copy_range"
    | "modify_sheet"
    | "modify_structure"
    | "modify_object"
    | "find"
    | "inspect_formula"
    | "recalculate"
    | "execute_officejs"
    | "restore_operation";
  arguments: {
    [k: string]: unknown | undefined;
  };
  nonce: Identifier;
  delivery_id: Identifier;
  operation_id?: Identifier;
  client_connection_id?: Identifier;
};
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "relay_command".
 */
export type RelayCommand = Command & {
  [k: string]: unknown | undefined;
};
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "result".
 */
export type Result = {
  [k: string]: unknown | undefined;
};
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "operation_status".
 */
export type OperationStatus = {
  [k: string]: unknown | undefined;
};
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "find_page".
 */
export type FindPage = {
  [k: string]: unknown | undefined;
};
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "range_page".
 */
export type RangePage = {
  [k: string]: unknown | undefined;
};
/**
 * Verified set_range response with explicit scope, live Excel-computed values and an honest rollback capability contract.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "set_range_result".
 */
export type SetRangeResult = {
  [k: string]: unknown | undefined;
};
/**
 * Safety metadata required on every successful write result. Additional operation-specific fields are allowed.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "write_result_safety".
 */
export type WriteResultSafety = {
  [k: string]: unknown | undefined;
} & {
  success: true;
  scope: "workbook" | "sheet" | "range" | "object";
  sheet?: string;
  sheet_id?: OfficeObjectId;
  affected_range?: string;
  affected_object?: string;
  summary: string;
  restore_supported: boolean;
  restore_token?: Token;
  undo_tool?: "restore_operation";
  [k: string]: unknown | undefined;
};
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "preview".
 */
export type Preview = {
  [k: string]: unknown | undefined;
} & {
  requires_confirmation: true;
  session: Identifier;
  scope: "workbook" | "sheet" | "range" | "object";
  sheet?: string;
  affected_range?: string;
  affected_object?: string;
  summary: string;
  restore_supported: boolean;
  code_hash?: string;
  effects?: "unknown";
  confirmation_token?: Token;
};

/**
 * Canonical wire and public input schemas. Runtime host readiness, token cryptography, Office capabilities and target geometry are checked separately.
 */
export interface ExcelLiveMCPProtocolV1 {
  [k: string]: unknown | undefined;
}
/**
 * Add-in acknowledgement for exactly one current delivery.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "acknowledgement".
 */
export interface Acknowledgement {
  version: Version;
  id: Identifier;
  session: Identifier;
  nonce: Identifier;
  delivery_id: Identifier;
  operation_id?: Identifier;
}
/**
 * Relay-owned SSE control event; command events use the command envelope directly.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "stream_control".
 */
export interface StreamControl {
  version: Version;
  type: "ready" | "heartbeat";
}
/**
 * Authenticated relay-issued identity for one MCP stdio connection.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "client_registration".
 */
export interface ClientRegistration {
  version: Version;
  client_connection_id: Identifier;
}
/**
 * Authenticated bounded process lease with separate optional application-request activity. Labels convey no authority.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "client_observation".
 */
export interface ClientObservation {
  client_connection_id: Identifier;
  label: "" | "codex" | "claude-desktop" | "claude-code" | "gemini-cli" | "antigravity" | "setup-probe";
  lease_updated_at: string;
  last_request_at?: string;
}
/**
 * Bounded owner-authenticated in-memory process leases and request activity, not a selected-workbook registry.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "client_status".
 */
export interface ClientStatus {
  version: Version;
  /**
   * @maxItems 128
   */
  connections: ClientObservation[];
}
/**
 * Owner-authenticated managed installation identity, not a workbook or client readiness claim.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "installation_status".
 */
export interface InstallationStatus {
  version: Version;
  installation_id: string;
  generation: number;
  origin: string;
  process_id: number;
}
/**
 * Add-in registration for one open workbook. Name and active sheet are display metadata only and never locate a session. A supplied resume credential requests the session it proves; its presence does not prove it is authentic.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "session_registration".
 */
export interface SessionRegistration {
  version: Version;
  connection_id: Identifier;
  name: string;
  active_sheet: string;
  resume_credential?: Token;
}
/**
 * Inert set_range snapshot for exact A1 formulas, typed constants/blanks, supported formatting, whole-row/column sizing and observed structural continuity. Matrix dimensions are checked semantically.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "set_range_snapshot".
 */
export interface SetRangeSnapshot {
  version: 1;
  sheet_id: OfficeObjectId;
  address: Range;
  row_count: number;
  column_count: number;
  /**
   * Workbook-session structural revision observed after change-event tracking was registered. Optional only for decoding legacy snapshots; restore requires it.
   */
  geometry_revision?: number;
  /**
   * @minItems 1
   */
  cells: [[TypedSnapshotCell, ...TypedSnapshotCell[]], ...[TypedSnapshotCell, ...TypedSnapshotCell[]][]];
  /**
   * @minItems 1
   */
  number_formats: [[string, ...string[]], ...[string, ...string[]][]];
  /**
   * @minItems 1
   */
  formatting?: [[SnapshotCellFormat, ...SnapshotCellFormat[]], ...[SnapshotCellFormat, ...SnapshotCellFormat[]][]];
  /**
   * @minItems 1
   */
  row_heights?: [number, ...number[]];
  /**
   * @minItems 1
   */
  column_widths?: [number, ...number[]];
  footprint: {
    contents: boolean;
    number_format: boolean;
    /**
     * @minItems 1
     */
    font?: [
      "name" | "size" | "bold" | "italic" | "underline" | "color",
      ...("name" | "size" | "bold" | "italic" | "underline" | "color")[]
    ];
    fill?: true;
    horizontal_alignment?: true;
    vertical_alignment?: true;
    wrap_text?: true;
    /**
     * @minItems 1
     */
    borders?: [SnapshotBorderEdge, ...SnapshotBorderEdge[]];
    row_height?: true;
    column_width?: true;
  };
}
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "snapshot_cell_format".
 */
export interface SnapshotCellFormat {
  font?: {
    name?: string;
    size?: number;
    bold?: boolean;
    italic?: boolean;
    underline?: string;
    color?: string;
  };
  fill?: string;
  horizontal_alignment?: string;
  vertical_alignment?: string;
  wrap_text?: boolean;
  /**
   * @minItems 1
   */
  borders?: [
    {
      edge: SnapshotBorderEdge;
      style: string;
      color: string;
      weight: string;
    },
    ...{
      edge: SnapshotBorderEdge;
      style: string;
      color: string;
      weight: string;
    }[]
  ];
}
/**
 * Authenticated transient Add-in registration. The host hashes snapshot but persists only its signed token and opaque reference.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "recovery_snapshot_registration".
 */
export interface RecoverySnapshotRegistration {
  version: Version;
  id: Identifier;
  session: Identifier;
  nonce: Identifier;
  delivery_id: Identifier;
  operation_id: Identifier;
  connection_id: Identifier;
  operation_kind: RecoveryOperationKind;
  snapshot_id: Identifier;
  snapshot: SetRangeSnapshot;
}
/**
 * Durable ACK that the host bound the verified snapshot digest to the source operation before mutation.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "recovery_snapshot_registration_result".
 */
export interface RecoverySnapshotRegistrationResult {
  version: Version;
  snapshot_id: Identifier;
  snapshot_digest: string;
  footprint_digest: string;
  restore_token: Token;
}
/**
 * Authenticated transient Add-in registration. The host hashes the verified post-mutation baseline but persists only its digest.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "recovery_baseline_registration".
 */
export interface RecoveryBaselineRegistration {
  version: Version;
  id: Identifier;
  session: Identifier;
  nonce: Identifier;
  delivery_id: Identifier;
  operation_id: Identifier;
  connection_id: Identifier;
  operation_kind: RecoveryOperationKind;
  snapshot_id: Identifier;
  snapshot_digest: string;
  footprint_digest: string;
  baseline: SetRangeSnapshot;
}
/**
 * Durable ACK that the host independently hashed and registered the actual post-mutation baseline.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "recovery_baseline_registration_result".
 */
export interface RecoveryBaselineRegistrationResult {
  version: Version;
  snapshot_id: Identifier;
  baseline_digest: string;
  baseline_attestation: Token;
  state: "ready";
}
/**
 * Current restore_operation asks the host to verify its token and durable source readiness before touching Excel.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "recovery_restore_authorization".
 */
export interface RecoveryRestoreAuthorization {
  version: Version;
  id: Identifier;
  session: Identifier;
  nonce: Identifier;
  delivery_id: Identifier;
  /**
   * Supply only when executing with force: true.
   */
  operation_id: string;
  connection_id: Identifier;
  restore_token: Token;
}
/**
 * Host-verified source binding. It is valid only for the current correlated restore delivery.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "recovery_restore_authorization_result".
 */
export interface RecoveryRestoreAuthorizationResult {
  version: Version;
  source_operation_id: Identifier;
  operation_kind: RecoveryOperationKind;
  snapshot_id: Identifier;
  snapshot_digest: string;
  footprint_digest: string;
  baseline_digest: string;
}
/**
 * The same authorized Add-in delivery reports that local restore and verification completed successfully.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "recovery_restored_registration".
 */
export interface RecoveryRestoredRegistration {
  version: Version;
  id: Identifier;
  session: Identifier;
  nonce: Identifier;
  delivery_id: Identifier;
  operation_id: Identifier;
  connection_id: Identifier;
  source_operation_id: Identifier;
  snapshot_id: Identifier;
  restore_token: Token;
}
/**
 * Durable ACK that source and current restore operation records were atomically staged as restored.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "recovery_restored_registration_result".
 */
export interface RecoveryRestoredRegistrationResult {
  version: Version;
  source_operation_id: Identifier;
  snapshot_id: Identifier;
  state: "restored";
}
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "font".
 */
export interface Font {
  name?: string;
  size?: number;
  bold?: boolean;
  italic?: boolean;
  underline?: "none" | "single" | "double" | "single_accountant" | "double_accountant";
  color?: string;
}
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "location".
 */
export interface Location {
  sheet: string;
  range: Range;
}
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "error".
 */
export interface Error {
  code:
    | "WORKBOOK_NOT_CONNECTED"
    | "WORKBOOK_NOT_FOUND"
    | "SHEET_NOT_FOUND"
    | "RANGE_INVALID"
    | "OBJECT_NOT_FOUND"
    | "API_NOT_SUPPORTED"
    | "OFFICEJS_ERROR"
    | "TIMEOUT"
    | "SESSION_DISCONNECTED"
    | "DESTRUCTIVE_CONFIRMATION_REQUIRED"
    | "OPERATION_OUTCOME_UNKNOWN"
    | "OPERATION_ID_CONFLICT"
    | "OPERATION_NOT_FOUND"
    | "RESTORE_CONFLICT"
    | "RESTORE_NOT_READY"
    | "RESTORE_KEY_UNAVAILABLE"
    | "OFFICEJS_UNSUPPORTED_SYNTAX"
    | "OFFICEJS_POLICY_VIOLATION"
    | "SCRIPT_BUDGET_EXCEEDED"
    | "CELL_TOO_LARGE"
    | "CURSOR_INVALID"
    | "CURSOR_EXPIRED"
    | "INVALID_ARGUMENTS"
    | "PROTOCOL_VERSION_UNSUPPORTED"
    | "UNKNOWN_TOOL"
    | "INVALID_RESULT";
  message: string;
  details?: unknown;
}
/**
 * List active workbook sessions; relay-local, no Excel execution.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_list_workbooks".
 */
export interface ToolListWorkbooks {}
/**
 * Select a workbook for this MCP connection only; relay-local.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_switch_workbook".
 */
export interface ToolSwitchWorkbook {
  session: Identifier;
}
/**
 * Query saved operation outcome/recovery independently of current workbook selection. Never re-executes; OPERATION_NOT_FOUND is not proof of non-execution.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_get_operation_status".
 */
export interface ToolGetOperationStatus {
  operation_id: Identifier;
}
/**
 * Read compact workbook metadata without cell dumps.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_get_workbook_context".
 */
export interface ToolGetWorkbookContext {
  session?: Identifier;
  include_selection?: boolean;
  include_objects?: boolean;
}
/**
 * Read current live selection, not a cached selection.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_get_selection".
 */
export interface ToolGetSelection {
  session?: Identifier;
}
/**
 * Native Excel range copy with relative references.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_copy_range".
 */
export interface ToolCopyRange {
  session?: Identifier;
  operation_id: Identifier;
  force?: boolean;
  source: Location;
  destination: Location;
  mode?: "all" | "values" | "formulas" | "formats";
}
/**
 * Delete contiguous whole worksheet rows and shift the remaining rows up using Excel. Omit force for a non-mutating preview. Execution requires force: true and a unique operation_id. MCP restore is unavailable.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_delete_rows".
 */
export interface ToolDeleteRows {
  session?: Identifier;
  operation_id?: Identifier;
  sheet: string;
  /**
   * First row to delete, numbered from 1.
   */
  row: number;
  count: number;
  force?: boolean;
}
/**
 * Set a native Excel dropdown on a contiguous A1 range without changing existing values or formulas. Pass replace: true to overwrite existing validation on any cell in the range.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_set_data_validation".
 */
export interface ToolSetDataValidation {
  session?: Identifier;
  operation_id: Identifier;
  sheet: string;
  range: Range;
  /**
   * Literal choices in dropdown order. No commas or line breaks. The joined list is limited to 255 characters including separators.
   *
   * @minItems 1
   * @maxItems 128
   */
  options: [string, ...string[]];
  allow_blank?: boolean;
  replace?: boolean;
}
/**
 * Type-specific settings validated by the capability adapter. Conditional format MVP accepts {type:'custom',formula} or {type:'cell_value',operator,formula1,formula2?}. Data validation MVP accepts list {type:'list',source,in_cell_dropdown?,ignore_blanks?}, custom {type:'custom',formula,ignore_blanks?}, or numeric/text-length {type:'whole_number'|'decimal'|'text_length',operator,formula1,formula2?,ignore_blanks?}. No callbacks or host objects.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "object_rule".
 */
export interface ObjectRule {
  [k: string]: unknown | undefined;
}
/**
 * Inspect a formula with capability-aware dependency metadata.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_inspect_formula".
 */
export interface ToolInspectFormula {
  session?: Identifier;
  sheet: string;
  cell: Cell;
}
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "formula_dependency_limitation".
 */
export interface FormulaDependencyLimitation {
  code: "API_NOT_SUPPORTED";
  message: string;
  requirement_set: "ExcelApi 1.12" | "ExcelApi 1.13";
}
/**
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "formula_dependency_error".
 */
export interface FormulaDependencyError {
  code: "OFFICEJS_ERROR";
  message: string;
}
/**
 * Exact formula/value inspection with independent direct dependency capability status.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "inspect_formula_result".
 */
export interface InspectFormulaResult {
  workbook: string;
  sheet: string;
  sheet_id: OfficeObjectId;
  cell: Cell;
  formula: string | null;
  is_formula: boolean;
  value: Scalar;
  value_type: string;
  precedents: FormulaDependency;
  dependents: FormulaDependency;
}
/**
 * Recalculate through Excel. Operation id protects state-changing execution from automatic retries.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_recalculate".
 */
export interface ToolRecalculate {
  session?: Identifier;
  operation_id: Identifier;
  mode?: "workbook" | "full";
}
/**
 * Restore only a ready, verified, non-conflicting snapshot. Token alone does not prove readiness.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "tool_restore_operation".
 */
export interface ToolRestoreOperation {
  session?: Identifier;
  operation_id: Identifier;
  restore_token: Token;
}
/**
 * Live values read from Excel after the write sync completed. Matrix geometry is verified by the adapter.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "set_range_after".
 */
export interface SetRangeAfter {
  address: Range;
  row_count: number;
  column_count: number;
  values: Values;
}
/**
 * Verified workbook-scoped recalculation response produced by Excel's calculation engine.
 *
 * This interface was referenced by `ExcelLiveMCPProtocolV1`'s JSON-Schema
 * via the `definition` "recalculate_result".
 */
export interface RecalculateResult {
  success: true;
  workbook: string;
  scope: "workbook";
  mode: "workbook" | "full";
  sheet_count: number;
  summary: string;
  restore_supported: false;
}
