package admin

import "encoding/json"

// ModelMetadata 表示模型能力元数据。nil 表示未知/继承，空切片与 false 表示显式覆盖。
type ModelMetadata struct {
	DisplayName      *string  `json:"display_name"`
	Description      *string  `json:"description"`
	ContextLength    *int64   `json:"context_length"`
	MaxOutputTokens  *int64   `json:"max_output_tokens"`
	InputModalities  []string `json:"input_modalities"`
	OutputModalities []string `json:"output_modalities"`
	Tools            *bool    `json:"-"`
	Reasoning        *bool    `json:"reasoning"`
	StructuredOutput *bool    `json:"structured_output"`
}

// modelMetadataWire 统一 API 与存储层的 capabilities 嵌套结构。
type modelMetadataWire struct {
	DisplayName      *string  `json:"display_name"`
	Description      *string  `json:"description"`
	ContextLength    *int64   `json:"context_length"`
	MaxOutputTokens  *int64   `json:"max_output_tokens"`
	InputModalities  []string `json:"input_modalities"`
	OutputModalities []string `json:"output_modalities"`
	Capabilities     struct {
		Tools            *bool `json:"tools"`
		Reasoning        *bool `json:"reasoning"`
		StructuredOutput *bool `json:"structured_output"`
	} `json:"capabilities"`
}

func (m ModelMetadata) MarshalJSON() ([]byte, error) {
	w := modelMetadataWire{
		DisplayName:      m.DisplayName,
		Description:      m.Description,
		ContextLength:    m.ContextLength,
		MaxOutputTokens:  m.MaxOutputTokens,
		InputModalities:  m.InputModalities,
		OutputModalities: m.OutputModalities,
	}
	w.Capabilities.Tools, w.Capabilities.Reasoning, w.Capabilities.StructuredOutput = m.Tools, m.Reasoning, m.StructuredOutput
	return json.Marshal(w)
}

func (m *ModelMetadata) UnmarshalJSON(body []byte) error {
	var w modelMetadataWire
	if err := json.Unmarshal(body, &w); err != nil {
		return err
	}
	*m = ModelMetadata{
		DisplayName:      w.DisplayName,
		Description:      w.Description,
		ContextLength:    w.ContextLength,
		MaxOutputTokens:  w.MaxOutputTokens,
		InputModalities:  w.InputModalities,
		OutputModalities: w.OutputModalities,
		Tools:            w.Capabilities.Tools,
		Reasoning:        w.Capabilities.Reasoning,
		StructuredOutput: w.Capabilities.StructuredOutput,
	}
	return nil
}

// Metadata is replaced as an override document, not patched. Null clears it.
type ModelMetadataInput struct {
	PublicName string         `json:"publicName"`
	Metadata   *ModelMetadata `json:"metadata"`
}
