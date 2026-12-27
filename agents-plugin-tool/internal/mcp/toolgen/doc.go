// Package toolgen compiles the deliberately small declaration-only TypeScript
// tool vocabulary to fresh Go MCP definitions. It has no runtime MCP dependency.
//
// Declarations live in namespace ws (nested namespaces are supported). Functions
// may export a local function under a keyword name (export { local as delete }).
// Functions take zero arguments or one optional/required inline object argument. Types are
// primitives, literal unions, nullable unions, arrays, nested objects and Record.
// Common type/interface declarations are ignored; referenced aliases require a
// schemaRef or rawSchema. Unsupported syntax fails instead of silently degrading.
//
// JSDoc prose is the full description. Each function requires @tier 0|1|2 and
// @brief text. @tool overrides its canonical dotted name. Schema tags apply to
// the annotated function's input or annotated property: @additionalProperties
// and @schemaOneOf take JSON; @requiredNil emits a typed nil required slice;
// @enumRef and @itemEnumRef take Go expressions; @schemaRef replaces a schema
// with a Go expression; @rawSchema replaces it with a JSON object. @default,
// @minimum, @maximum, @minItems, @maxItems and @uniqueItems take JSON values.
// @itemAdditionalProperties sets items.additionalProperties;
// @itemDescription adds items.description; @emptyDescription retains an empty
// description. int and @integer map to integer. @union oneOf switches an
// anyOf union to oneOf. @requiredEmpty emits []string{}; @omitProperties removes
// the properties key. enumRef propagates through scalar/array unions and copies
// shared slices; nullable enum references append nil. Tags continue over subsequent
// JSDoc lines until the next tag. ${wsusercmd.MaxName} in descriptions emits
// fmt.Sprint of that Go constant. Only referenced internal Go packages import.
//
// Function-only @returnsGo pkg.Type, pkg.Type[] or pkg.Type[] | null derives ReturnShape from
// module-relative internal Go sources, using encoding/json field names, optional
// fields, nullability and marshal conventions. Named structs have deterministic
// reusable definitions; unsupported or ambiguous shapes fail generation.
// Alternatively @returnShape carries explicit multiline TypeScript text for
// maps/unions. These tags are mutually exclusive and never change ReturnType,
// input schemas, generated imports or brief signatures. Module discovery is lazy,
// so declarations without Go bindings need no go.mod. Extraction is offline and
// parses only transitively referenced internal packages, independent of host OS.
// Root arrays are non-null unless the binding explicitly includes | null;
// field nullability continues to follow the Go type and JSON options.
//
// Function-only @catalogReturn auto | <TS> populates CatalogReturn for compact
// catalog rendering without changing ReturnType or ReturnShape: auto derives a
// one-level anonymous inline TypeScript type from @returnsGo; explicit text is
// collapsed onto one line and rejects top-level type, interface or namespace
// declarations. Function-only @wireDesc replaces the wire tool description while
// preserving the full JSDoc prose in DocDescription and recording the wire text
// in WireDesc. On a top-level parameter, @wireDesc likewise replaces only the
// property's wire schema description (including a @rawSchema one), retaining the
// full prose in Description and recording WireDesc; it excludes @wireOmit,
// @emptyDescription and @schemaRef. Parameter-only @wireOmit (no value) omits the
// property's wire schema description while retaining its full prose and setting
// WireOmit in catalog metadata.
package toolgen
