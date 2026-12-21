package workflow

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var credentialIDPattern = regexp.MustCompile(`^cred_[0-9a-f]{32}$`)

// ErrInvalidDefinition identifies a semantically invalid workflow definition.
var ErrInvalidDefinition = errors.New("invalid workflow definition")

// ValidationCode is a stable machine-readable validation category.
type ValidationCode string

const (
	CodeRequired            ValidationCode = "required"
	CodeDuplicate           ValidationCode = "duplicate"
	CodeUnsupported         ValidationCode = "unsupported"
	CodeInvalid             ValidationCode = "invalid"
	CodeUnknownDependency   ValidationCode = "unknown_dependency"
	CodeDuplicateDependency ValidationCode = "duplicate_dependency"
)

// ValidationError describes one semantic problem in a workflow definition.
type ValidationError struct {
	Code   ValidationCode
	NodeID string
	Field  string
	Value  string
}

func (validationError ValidationError) Error() string {
	location := validationError.Field
	if validationError.NodeID != "" {
		location = fmt.Sprintf("node %q field %s", validationError.NodeID, validationError.Field)
	}
	if validationError.Value != "" {
		return fmt.Sprintf("%s: %s (%q)", location, validationError.Code, validationError.Value)
	}
	return fmt.Sprintf("%s: %s", location, validationError.Code)
}

// ValidationErrors contains all semantic problems in deterministic order.
type ValidationErrors []ValidationError

func (validationErrors ValidationErrors) Error() string {
	messages := make([]string, 0, len(validationErrors))
	for _, validationError := range validationErrors {
		messages = append(messages, validationError.Error())
	}
	return fmt.Sprintf("%s: %s", ErrInvalidDefinition, strings.Join(messages, "; "))
}

func (validationErrors ValidationErrors) Is(target error) bool {
	return target == ErrInvalidDefinition
}

// Validate checks whether a parsed definition is safe to pass to the DAG compiler.
func Validate(definition Definition) error {
	schema, validationErrors := validateBasics(definition)
	if definition.Name == "" {
		validationErrors = append(validationErrors, ValidationError{Code: CodeRequired, Field: "name"})
	}
	if len(definition.Nodes) == 0 {
		validationErrors = append(validationErrors, ValidationError{Code: CodeRequired, Field: "nodes"})
	}
	inputFields := make([]string, 0, len(definition.Input))
	for field := range definition.Input {
		inputFields = append(inputFields, field)
	}
	sort.Strings(inputFields)
	for _, field := range inputFields {
		if !isSupportedInputType(definition.Input[field]) {
			validationErrors = append(validationErrors, ValidationError{
				Code: CodeUnsupported, Field: "input." + field, Value: definition.Input[field],
			})
		}
	}

	nodeTypes := make(map[string]NodeType, len(definition.Nodes))
	knownNodeIDs := make(map[string]struct{}, len(definition.Nodes))
	for _, node := range definition.Nodes {
		if node.ID != "" {
			nodeTypes[node.ID] = node.Type
			knownNodeIDs[node.ID] = struct{}{}
		}
	}

	seenNodeIDs := make(map[string]struct{}, len(definition.Nodes))
	for index, node := range definition.Nodes {
		if node.ID == "" {
			validationErrors = append(validationErrors, ValidationError{
				Code:  CodeRequired,
				Field: "nodes[" + strconv.Itoa(index) + "].id",
			})
		} else if _, exists := seenNodeIDs[node.ID]; exists {
			validationErrors = append(validationErrors, ValidationError{
				Code:   CodeDuplicate,
				NodeID: node.ID,
				Field:  "id",
				Value:  node.ID,
			})
		} else {
			seenNodeIDs[node.ID] = struct{}{}
		}

		if !isSupportedNodeType(node.Type) {
			validationErrors = append(validationErrors, ValidationError{
				Code:   CodeUnsupported,
				NodeID: node.ID,
				Field:  "type",
				Value:  string(node.Type),
			})
		}

		seenDependencies := make(map[string]struct{}, len(node.DependsOn))
		for _, dependency := range node.DependsOn {
			if _, exists := seenDependencies[dependency]; exists {
				validationErrors = append(validationErrors, ValidationError{
					Code:   CodeDuplicateDependency,
					NodeID: node.ID,
					Field:  "depends_on",
					Value:  dependency,
				})
				continue
			}
			seenDependencies[dependency] = struct{}{}
			if _, exists := knownNodeIDs[dependency]; !exists {
				validationErrors = append(validationErrors, ValidationError{
					Code:   CodeUnknownDependency,
					NodeID: node.ID,
					Field:  "depends_on",
					Value:  dependency,
				})
			}
		}

		validationErrors = append(validationErrors, validateBranch(node, nodeTypes)...)
		bindingNames := make([]string, 0, len(node.Inputs))
		for name := range node.Inputs {
			bindingNames = append(bindingNames, name)
		}
		sort.Strings(bindingNames)
		for _, name := range bindingNames {
			binding := node.Inputs[name]
			field := "inputs." + name
			if name == "" {
				validationErrors = append(validationErrors, ValidationError{Code: CodeRequired, NodeID: node.ID, Field: field})
			}
			if binding.From == "" {
				validationErrors = append(validationErrors, ValidationError{Code: CodeRequired, NodeID: node.ID, Field: field + ".from"})
			} else if !validBindingSource(binding.From, schema, seenDependencies) {
				validationErrors = append(validationErrors, ValidationError{Code: CodeInvalid, NodeID: node.ID, Field: field + ".from", Value: binding.From})
			}
			if binding.Type != "" && !isSupportedInputType(binding.Type) {
				validationErrors = append(validationErrors, ValidationError{Code: CodeUnsupported, NodeID: node.ID, Field: field + ".type", Value: binding.Type})
			}
		}

		if node.CredentialID != "" {
			invalid := !credentialIDPattern.MatchString(node.CredentialID) || (node.Type != NodeTypeHTTP && node.Type != NodeTypeLLM)
			reserved := func(h string) bool {
				return strings.EqualFold(h, "Authorization") || strings.EqualFold(h, "X-API-Key") || strings.EqualFold(h, "Proxy-Authorization") || strings.EqualFold(h, "Cookie")
			}
			for h := range node.Headers {
				if reserved(h) {
					invalid = true
				}
			}
			if invalid || reserved(node.IdempotencyHeader) {
				validationErrors = append(validationErrors, ValidationError{Code: CodeInvalid, NodeID: node.ID, Field: "credential_id"})
			}
		}
		if node.OptionalSource && (node.Type != NodeTypeHTTP || (node.Method != "" && !strings.EqualFold(node.Method, "GET"))) {
			validationErrors = append(validationErrors, ValidationError{Code: CodeInvalid, NodeID: node.ID, Field: "optional_source", Value: "requires HTTP GET"})
		}
		if checked, err := (&renderer{node: node, schema: schema}).render(); err != nil {
			validationErrors = append(validationErrors, err.(ValidationErrors)...)
		} else if IsDataNode(node.Type) {
			validationErrors = append(validationErrors, ValidateDataNode(checked)...)
		}
		if node.Timeout < 0 {
			validationErrors = append(validationErrors, ValidationError{Code: CodeInvalid, NodeID: node.ID, Field: "timeout"})
		}
		if node.Retry.MaxAttempts < 0 {
			validationErrors = append(validationErrors, ValidationError{Code: CodeInvalid, NodeID: node.ID, Field: "retry.max_attempts"})
		}
		if node.Retry.Backoff < 0 {
			validationErrors = append(validationErrors, ValidationError{Code: CodeInvalid, NodeID: node.ID, Field: "retry.backoff"})
		}
		if !isSupportedExecutionPolicy(node.ExecutionPolicy) {
			validationErrors = append(validationErrors, ValidationError{
				Code: CodeUnsupported, NodeID: node.ID, Field: "execution_policy", Value: string(node.ExecutionPolicy),
			})
		}
		if node.Type == NodeTypeTool && node.Tool == "" {
			validationErrors = append(validationErrors, ValidationError{Code: CodeRequired, NodeID: node.ID, Field: toolField(index, node.ID)})
		}
		if node.Type == NodeTypeHTTP && node.URL == "" {
			validationErrors = append(validationErrors, ValidationError{Code: CodeRequired, NodeID: node.ID, Field: "url"})
		}
	}

	if len(validationErrors) > 0 {
		return validationErrors
	}
	return nil
}

func validBindingSource(source string, workflowInput map[string]string, dependencies map[string]struct{}) bool {
	parts := strings.Split(source, ".")
	if len(parts) >= 2 && (parts[0] == "workflow" || parts[0] == "input") {
		_, declared := workflowInput[parts[1]]
		return declared && nonEmptyPath(parts[1:])
	}
	if len(parts) >= 2 && parts[0] == "dependencies" {
		_, direct := dependencies[parts[1]]
		return direct && nonEmptyPath(parts[1:])
	}
	return false
}

func nonEmptyPath(parts []string) bool {
	for _, part := range parts {
		if part == "" {
			return false
		}
	}
	return true
}

func isSupportedExecutionPolicy(policy ExecutionPolicy) bool {
	switch policy {
	case "", ExecutionPolicyUnknown, ExecutionPolicyReplaySafe, ExecutionPolicyIdempotent:
		return true
	default:
		return false
	}
}

func isSupportedInputType(inputType string) bool {
	switch inputType {
	case "string", "integer", "number", "boolean", "object", "array":
		return true
	default:
		return false
	}
}

func isSupportedNodeType(nodeType NodeType) bool {
	switch nodeType {
	case NodeTypeIf, NodeTypeStart, NodeTypeTemplate, NodeTypeOutput, NodeTypeExtract, NodeTypeTransform, NodeTypeFilter, NodeTypeMerge, NodeTypeLLM, NodeTypeHTTP, NodeTypeTool, NodeTypeMCP, NodeTypeCode, NodeTypeCondition, NodeTypeAggregate:
		return true
	default:
		return false
	}
}

func toolField(index int, nodeID string) string {
	if nodeID == "" {
		return "nodes[" + strconv.Itoa(index) + "].tool"
	}
	return "tool"
}
