package cli

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/spf13/cobra"
	"github.com/woomai/provanity/internal/local"
	"github.com/woomai/provanity/internal/tui"
	"github.com/woomai/provanity/internal/vanity"
)

type devicesProbedMsg struct {
	count int
}

type wizardMode struct {
	key         string
	label       string
	description string
}

type wizardChoice struct {
	key         string
	label       string
	description string
}

type wizardFieldKind int

const (
	wizardFieldText wizardFieldKind = iota
	wizardFieldChoice
)

type wizardField struct {
	key          string
	title        string
	description  string
	kind         wizardFieldKind
	defaultValue string
	required     bool
	choices      []wizardChoice
	include      func(map[string]string) bool
	validate     func(string) error
	placeholder  bool
	singleChar   bool
}

type wizardModel struct {
	modes        []wizardMode
	modeCursor   int
	selectedMode string
	fields       []wizardField
	fieldIndex   int
	choiceCursor int
	input        string
	values       map[string]string
	width        int
	canceled     bool
	done         bool
	args         []string
	err          error
	status       string
}

var (
	wizardSubtleStyle     = tui.MutedStyle
	wizardSelectedStyle   = tui.TealStyle
	wizardErrorStyle      = tui.RedStyle
	wizardInfoStyle       = lipgloss.NewStyle().Foreground(tui.YellowColor())
	wizardCursorStyle     = lipgloss.NewStyle().Foreground(tui.PinkColor()).Bold(true)
	wizardInputStyle      = lipgloss.NewStyle().Foreground(tui.StrongColor()).Bold(true)
	wizardChoiceLabelDim  = lipgloss.NewStyle().Foreground(tui.MutedColor())
	wizardChoiceDescStyle = lipgloss.NewStyle().Foreground(tui.DimColor())
)

func runInteractiveWizard(cmd *cobra.Command) error {
	if !isTerminal() {
		return cmd.Help()
	}

	model := newWizardModel()
	program := tea.NewProgram(
		model,
		tea.WithInput(cmd.InOrStdin()),
		tea.WithOutput(cmd.OutOrStdout()),
		tea.WithAltScreen(),
	)
	finalModel, err := program.Run()
	if err != nil {
		return err
	}

	final := finalModel.(wizardModel)
	if final.canceled {
		fmt.Fprintln(cmd.OutOrStdout(), "向导已取消")
		return nil
	}
	if final.err != nil {
		return final.err
	}
	if len(final.args) == 0 {
		return cmd.Help()
	}

	next := NewRootCommand()
	next.SetArgs(final.args)
	next.SetIn(cmd.InOrStdin())
	next.SetOut(cmd.OutOrStdout())
	next.SetErr(cmd.ErrOrStderr())
	return next.ExecuteContext(cmd.Context())
}

func newWizardModel() wizardModel {
	return wizardModel{
		modes: []wizardMode{
			{key: "generate", label: "生成 EVM 钱包", description: "搜索 EVM 地址并打印最终私钥。"},
			{key: "generate_tron", label: "生成 Tron 钱包", description: "搜索 Tron 地址并打印最终私钥。"},
			{key: "quit", label: "退出", description: "不运行任何命令直接离开。"},
		},
		values: make(map[string]string),
		status: "",
	}
}

func (m wizardModel) Init() tea.Cmd {
	return probeDevicesCmd()
}

func probeDevicesCmd() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		devs, err := local.ProbeDevices(ctx)
		if err != nil {
			return devicesProbedMsg{count: -1}
		}
		return devicesProbedMsg{count: len(devs)}
	}
}

func (m wizardModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
	case devicesProbedMsg:
		if msg.count == 1 {
			m.values["devices"] = "all"
			m.values["_device_count"] = "1"
			if m.selectedMode != "" && m.fieldIndex >= 0 && m.fieldIndex < len(m.fields) {
				if m.fields[m.fieldIndex].key == "devices" {
					if m.nextField() {
						m.resetCurrentField()
					} else {
						m.finish()
						return m, tea.Quit
					}
				}
			}
		}
		return m, nil
	case tea.KeyMsg:
		return m.updateKey(msg)
	}
	return m, nil
}

func (m wizardModel) updateKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c", "esc":
		m.canceled = true
		return m, tea.Quit
	case "left":
		if m.selectedMode != "" {
			m.previousField()
		}
		return m, nil
	}

	if m.selectedMode == "" {
		return m.updateModeKey(msg)
	}
	return m.updateFieldKey(msg)
}

func (m wizardModel) updateModeKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	modes := m.currentModes()
	if len(modes) == 0 {
		return m, nil
	}
	if m.modeCursor >= len(modes) {
		m.modeCursor = len(modes) - 1
	}

	switch msg.String() {
	case "up":
		if m.modeCursor > 0 {
			m.modeCursor--
		}
	case "down":
		if m.modeCursor < len(modes)-1 {
			m.modeCursor++
		}
	case "enter":
		mode := modes[m.modeCursor].key
		switch mode {
		case "quit":
			m.canceled = true
			return m, tea.Quit
		default:
			m.selectedMode = mode
			m.fields = wizardFields(mode)
			m.fieldIndex = m.firstVisibleField()
			m.resetCurrentField()
		}
	}
	return m, nil
}

func (m wizardModel) updateFieldKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	field, ok := m.currentField()
	if !ok {
		m.finish()
		return m, tea.Quit
	}

	if field.kind == wizardFieldChoice {
		switch msg.String() {
		case "up":
			if m.choiceCursor > 0 {
				m.choiceCursor--
			}
		case "down":
			if m.choiceCursor < len(field.choices)-1 {
				m.choiceCursor++
			}
		case "enter":
			m.values[field.key] = field.choices[m.choiceCursor].key
			if m.nextField() {
				m.resetCurrentField()
				return m, nil
			}
			m.finish()
			return m, tea.Quit
		}
		return m, nil
	}

	switch msg.String() {
	case "enter":
		value := strings.TrimSpace(m.input)
		if value == "" && field.placeholder {
			value = field.defaultValue
		}
		if err := validateWizardField(field, value); err != nil {
			m.status = err.Error()
			return m, nil
		}
		m.values[field.key] = value
		if m.nextField() {
			m.resetCurrentField()
			return m, nil
		}
		m.finish()
		return m, tea.Quit
	case "backspace":
		m.input = trimLastRune(m.input)
	case " ":
		if !field.singleChar {
			m.input += " "
		}
	default:
		if msg.Type == tea.KeyRunes {
			if field.singleChar {
				runes := msg.Runes
				if len(runes) > 0 {
					m.input = string(runes[len(runes)-1])
				}
			} else {
				m.input += string(msg.Runes)
			}
		}
	}
	// Validate as the user types so an invalid format is flagged immediately;
	// Enter stays blocked until it parses (see the "enter" case above).
	m.status = m.liveStatus(field, m.input)
	return m, nil
}

// liveStatus returns the validation error for the in-progress text input, or ""
// when the value is empty (nothing to flag yet) or valid. It reuses the same
// check Enter runs, so the live message matches the one that blocks advancing.
func (m wizardModel) liveStatus(field wizardField, input string) string {
	if field.kind != wizardFieldText {
		return ""
	}
	value := strings.TrimSpace(input)
	if value == "" {
		return ""
	}
	if err := validateWizardField(field, value); err != nil {
		return err.Error()
	}
	return ""
}

func (m *wizardModel) finish() {
	args, err := wizardArgsForMode(m.selectedMode, m.values)
	if err != nil {
		m.err = err
		return
	}
	m.args = args
	m.done = true
}

func (m wizardModel) View() string {
	width := m.width
	if width <= 0 {
		width = 88
	}
	if width > 110 {
		width = 110
	}
	panelWidth := width - 4
	if panelWidth < 50 {
		panelWidth = 50
	}

	var b strings.Builder
	b.WriteString(wizardHeader(panelWidth))
	b.WriteString("\n\n")

	if m.selectedMode == "" {
		b.WriteString(m.modeView(panelWidth))
	} else {
		b.WriteString(m.fieldView(panelWidth))
	}

	b.WriteString("\n")
	if m.status != "" {
		style := wizardSubtleStyle
		if strings.HasPrefix(m.status, "无效") || strings.Contains(m.status, "必填") || strings.Contains(m.status, "必须") {
			style = wizardErrorStyle
		} else if strings.HasPrefix(m.status, "Enter") {
			style = wizardInfoStyle
		}
		b.WriteString("  ")
		b.WriteString(style.Render(m.status))
		b.WriteString("\n")
	}
	b.WriteString("\n")
	b.WriteString("  ")
	b.WriteString(wizardFooter(m))
	b.WriteString("\n")
	return b.String()
}

func wizardHeader(width int) string {
	logo := tui.Logo()
	return tui.Panel("", logo, width, tui.AccentColor())
}

func wizardFooter(m wizardModel) string {
	items := []tui.HelpItem{
		{Key: "↑↓", Desc: "移动"},
		{Key: "Enter", Desc: "确认"},
	}
	if m.selectedMode != "" {
		items = append(items, tui.HelpItem{Key: "←", Desc: "返回"})
	}
	items = append(items, tui.HelpItem{Key: "esc", Desc: "取消"})
	return tui.HelpBar(items...)
}

func (m wizardModel) modeView(width int) string {
	modes := m.currentModes()
	labelWidth := 0
	for _, mode := range modes {
		if w := len([]rune(mode.label)); w > labelWidth {
			labelWidth = w
		}
	}
	labelWidth += 2

	var inner strings.Builder
	for i, mode := range modes {
		cursor := "  "
		labelStyle := wizardChoiceLabelDim
		descStyle := wizardChoiceDescStyle
		if i == m.modeCursor {
			cursor = wizardCursorStyle.Render("▸ ")
			labelStyle = wizardSelectedStyle
			descStyle = wizardSubtleStyle
		}
		inner.WriteString(cursor)
		inner.WriteString(labelStyle.Render(padRight(mode.label, labelWidth)))
		if mode.description != "" {
			inner.WriteString(descStyle.Render(mode.description))
		}
		if i != len(modes)-1 {
			inner.WriteString("\n")
		}
	}
	return tui.Panel("选择模式", inner.String(), width, tui.AccentColor())
}

func (m wizardModel) currentModes() []wizardMode {
	return m.modes
}

func (m wizardModel) fieldView(width int) string {
	field, ok := m.currentField()
	if !ok {
		return ""
	}

	visibleIndex, visibleTotal := m.visiblePosition()
	stepBadge := tui.Badge(fmt.Sprintf(" %s ", strings.ToUpper(wizardModeLabel(m.selectedMode))), "#0B0B14", "#7C5CFF")
	stepLabel := wizardSubtleStyle.Render(fmt.Sprintf("第 %d / %d 步", visibleIndex, visibleTotal))
	heading := stepBadge + "  " + stepLabel

	var inner strings.Builder
	inner.WriteString(heading)
	inner.WriteString("\n")
	if field.description != "" {
		inner.WriteString(wizardSubtleStyle.Render(truncateWizard(field.description, width-4)))
		inner.WriteString("\n")
	}
	inner.WriteString("\n")

	if field.kind == wizardFieldChoice {
		for i, choice := range field.choices {
			cursor := "  "
			labelStyle := wizardChoiceLabelDim
			descStyle := wizardChoiceDescStyle
			if i == m.choiceCursor {
				cursor = wizardCursorStyle.Render("▸ ")
				labelStyle = wizardSelectedStyle
				descStyle = wizardSubtleStyle
			}
			inner.WriteString(cursor)
			inner.WriteString(labelStyle.Render(choice.label))
			if choice.description != "" {
				inner.WriteString("\n    ")
				inner.WriteString(descStyle.Render(choice.description))
			}
			if i != len(field.choices)-1 {
				inner.WriteString("\n")
			}
		}
	} else {
		value := m.input
		inner.WriteString(wizardCursorStyle.Render("❯ "))
		if value == "" {
			hint := "（开始输入）"
			if field.placeholder && field.defaultValue != "" {
				hint = field.defaultValue
			}
			inner.WriteString(wizardChoiceDescStyle.Render(hint))
		} else {
			inner.WriteString(wizardInputStyle.Render(truncateWizard(value, width-6)))
		}
		inner.WriteString(wizardCursorStyle.Render("_"))
	}

	if preview := m.fieldPreview(field); preview != "" {
		inner.WriteString("\n\n")
		inner.WriteString(wizardChoiceDescStyle.Render(truncateWizard(preview, width-4)))
	}

	panel := tui.Panel(field.title, inner.String(), width, tui.PinkColor())

	if summary := m.summaryView(width); summary != "" {
		return panel + "\n\n" + summary
	}
	return panel
}

func (m wizardModel) fieldPreview(field wizardField) string {
	switch field.key {
	case "pattern_value":
		value := strings.TrimSpace(m.input)
		if value == "" {
			value = field.defaultValue
		}
		if pattern, err := vanity.ParsePattern("pattern:" + value); err == nil {
			value = strings.TrimPrefix(pattern.String(), "pattern:")
		}
		return fmt.Sprintf("结果示例：--pattern pattern:%s -> 0x%s...", value, value)
	case "pattern_leading_hex":
		leading := strings.ToLower(strings.TrimSpace(m.input))
		if leading == "" {
			leading = field.defaultValue
		}
		count := valueOrDefault(m.values, "pattern_leading_count", "10")
		return fmt.Sprintf("结果示例：--pattern leading:%s:%s -> 0x%s...", leading, count, repeatedLeadingPreview(leading, count))
	case "pattern_leading_count":
		count := strings.TrimSpace(m.input)
		if count == "" {
			count = field.defaultValue
		}
		leading := valueOrDefault(m.values, "pattern_leading_hex", "0")
		return fmt.Sprintf("结果示例：--pattern leading:%s:%s -> 0x%s...", leading, count, repeatedLeadingPreview(leading, count))
	case "tron_prefix_value":
		value := strings.TrimSpace(m.input)
		if value == "" {
			value = field.defaultValue
		}
		if pattern, err := vanity.ParseTronPattern("prefix:" + value); err == nil {
			value = strings.TrimPrefix(pattern.String(), "prefix:")
		}
		return fmt.Sprintf("结果示例：--pattern prefix:%s -> T%s...", value, value)
	case "tron_suffix_value":
		value := strings.TrimSpace(m.input)
		if value == "" {
			value = field.defaultValue
		}
		if pattern, err := vanity.ParseTronPattern("suffix:" + value); err == nil {
			value = strings.TrimPrefix(pattern.String(), "suffix:")
		}
		return fmt.Sprintf("结果示例：--pattern suffix:%s -> ...%s", value, value)
	case "tron_mode":
		// Live example for the highlighted choice so the difference between
		// prefix and suffix is obvious before picking one.
		mode := "prefix"
		if m.choiceCursor >= 0 && m.choiceCursor < len(field.choices) {
			mode = field.choices[m.choiceCursor].key
		}
		if mode == "suffix" {
			return "结果示例：--pattern suffix:xyz -> 地址以 ...xyz 结尾"
		}
		return "结果示例：--pattern prefix:ABC -> 地址以 TABC... 开头"
	default:
		return ""
	}
}

func (m wizardModel) summaryView(width int) string {
	var rows []string
	for _, field := range m.fields {
		if !m.fieldVisible(field) {
			continue
		}
		value, ok := m.values[field.key]
		if !ok || value == "" {
			continue
		}
		key := wizardChoiceLabelDim.Render(padRight(field.title+"：", 22))
		val := wizardInputStyle.Render(displayWizardValue(field, value))
		rows = append(rows, key+" "+val)
	}
	if len(rows) == 0 {
		return ""
	}
	body := strings.Join(rows, "\n")
	return tui.Panel("当前选择", body, width, tui.MutedColor())
}

func padRight(value string, width int) string {
	runes := []rune(value)
	if len(runes) >= width {
		return value
	}
	return value + strings.Repeat(" ", width-len(runes))
}

func (m wizardModel) currentField() (wizardField, bool) {
	if m.fieldIndex < 0 || m.fieldIndex >= len(m.fields) {
		return wizardField{}, false
	}
	field := m.fields[m.fieldIndex]
	if !m.fieldVisible(field) {
		return wizardField{}, false
	}
	return field, true
}

func (m wizardModel) fieldVisible(field wizardField) bool {
	return field.include == nil || field.include(m.values)
}

func (m wizardModel) firstVisibleField() int {
	for i, field := range m.fields {
		if m.fieldVisible(field) {
			return i
		}
	}
	return -1
}

func (m *wizardModel) nextField() bool {
	for i := m.fieldIndex + 1; i < len(m.fields); i++ {
		if m.fieldVisible(m.fields[i]) {
			m.fieldIndex = i
			return true
		}
	}
	return false
}

func (m *wizardModel) previousField() bool {
	for i := m.fieldIndex - 1; i >= 0; i-- {
		if m.fieldVisible(m.fields[i]) {
			m.fieldIndex = i
			m.resetCurrentField()
			return true
		}
	}
	mode := m.selectedMode
	m.selectedMode = ""
	m.fields = nil
	m.fieldIndex = 0
	m.modeCursor = modeIndex(m.currentModes(), mode)
	m.status = ""
	return true
}

func (m *wizardModel) resetCurrentField() {
	field, ok := m.currentField()
	if !ok {
		return
	}
	m.status = ""
	value := valueOrDefault(m.values, field.key, field.defaultValue)
	if field.kind == wizardFieldText {
		if field.placeholder {
			if existing, ok := m.values[field.key]; ok {
				m.input = existing
			} else {
				m.input = ""
			}
		} else {
			m.input = value
		}
		return
	}
	m.input = ""
	m.choiceCursor = 0
	for i, choice := range field.choices {
		if choice.key == value {
			m.choiceCursor = i
			return
		}
	}
}

func (m wizardModel) visiblePosition() (int, int) {
	position := 0
	total := 0
	for i, field := range m.fields {
		if !m.fieldVisible(field) {
			continue
		}
		total++
		if i <= m.fieldIndex {
			position = total
		}
	}
	return position, total
}

func wizardFields(mode string) []wizardField {
	switch mode {
	case "generate":
		return append(patternFields(),
			devicesField(true),
			deviceIDsField(),
		)
	case "generate_tron":
		return append(tronPatternFields(),
			devicesField(true),
			deviceIDsField(),
		)
	case "bench":
		return []wizardField{
			devicesField(false),
			deviceIDsField(),
			durationField("duration", "时长", "10s"),
			customDurationField("duration_custom", "自定义时长", "duration"),
		}
	default:
		return nil
	}
}

func tronPatternFields() []wizardField {
	return []wizardField{
		choiceFieldWithDescription("tron_mode", "Tron 匹配模式", "prefix", "匹配地址的开头或结尾。", []wizardChoice{
			{key: "prefix", label: "前缀模式", description: "紧跟在开头字母 T 后面的字符——例如 prefix:ABC -> TABC…"},
			{key: "suffix", label: "后缀模式", description: "地址末尾的字符——例如 suffix:xyz -> …xyz"},
		}),
		placeholderTextField("tron_prefix_value", "前缀值", "ABC", validateTronPrefixValue, valueIs("tron_mode", "prefix"), fmt.Sprintf("隐含的开头字母 T 之后 1–%d 个 Base58 字符。", vanity.MaxTronConcretePos), false),
		placeholderTextField("tron_suffix_value", "后缀值", "xyz", validateTronSuffixValue, valueIs("tron_mode", "suffix"), fmt.Sprintf("末尾 1–%d 个 Base58 字符。", vanity.MaxTronSuffixLen), false),
	}
}

func patternFields() []wizardField {
	return []wizardField{
		choiceFieldWithDescription("pattern_format", "模式类型", "leading", "先选择匹配模式类型；后续步骤只询问对应参数。", []wizardChoice{
			{key: "leading", label: "前缀模式", description: "在地址开头重复同一个十六进制字符——例如 0x0000…"},
			{key: "pattern", label: "自定义模式", description: "确切的十六进制位，可用 X / * 通配——例如 deadXXXXbeef。"},
		}),
		placeholderTextField("pattern_leading_hex", "前缀字符", "0", validateLeadingHex, valueIs("pattern_format", "leading"), "一个十六进制数字（0–f）。输入会替换当前值。", true),
		placeholderTextField("pattern_leading_count", "前缀长度", "10", validateLeadingCount, valueIs("pattern_format", "leading"), "要匹配的开头字符数（1–40）。按 Enter 使用占位值。", false),
		placeholderTextField("pattern_value", "模式值", "deadXXXXbeef", validatePatternValue, valueIs("pattern_format", "pattern"), "1–40 个十六进制位；X、x、*、? 各匹配一位。按 Enter 使用占位值。", false),
	}
}

func devicesField(allowSelect bool) wizardField {
	choices := []wizardChoice{
		{key: "all", label: "所有设备", description: "使用后端报告的每一个 CUDA 设备。"},
	}
	if allowSelect {
		choices = append(choices, wizardChoice{key: "select", label: "运行前选择 GPU", description: "探测设备并打开 GPU 选择器。"})
	}
	choices = append(choices, wizardChoice{key: "custom", label: "自定义设备 ID", description: "输入逗号分隔的列表，例如 0,1。"})
	field := choiceField("devices", "设备", "all", choices)
	field.include = func(values map[string]string) bool {
		return values["_device_count"] != "1"
	}
	return field
}

func deviceIDsField() wizardField {
	return textFieldWithInclude("device_ids", "设备 ID", "0", true, func(value string) error {
		_, requestedSelection, err := local.ParseDeviceIDs(value)
		if err != nil {
			return err
		}
		if requestedSelection {
			return fmt.Errorf("请改用“运行前选择 GPU”选项")
		}
		return nil
	}, valueIs("devices", "custom"))
}

func durationField(key, title, defaultValue string) wizardField {
	return durationFieldWithInclude(key, title, defaultValue, nil)
}

func durationFieldWithInclude(key, title, defaultValue string, include func(map[string]string) bool) wizardField {
	return choiceFieldWithInclude(key, title, defaultValue, []wizardChoice{
		{key: "2s", label: "2s", description: "快速健康检查。"},
		{key: "10s", label: "10s", description: "短时基准测试。"},
		{key: "30s", label: "30s", description: "更稳定的样本。"},
		{key: "60s", label: "60s", description: "发布版风格的基线。"},
		{key: "custom", label: "自定义", description: "输入其他 Go 时长，例如 90s 或 2m。"},
	}, include)
}

func textFieldWithInclude(key, title, defaultValue string, required bool, validate func(string) error, include func(map[string]string) bool) wizardField {
	return wizardField{
		key:          key,
		title:        title,
		kind:         wizardFieldText,
		defaultValue: defaultValue,
		required:     required,
		validate:     validate,
		include:      include,
	}
}

func placeholderTextField(key, title, defaultValue string, validate func(string) error, include func(map[string]string) bool, description string, singleChar bool) wizardField {
	field := textFieldWithInclude(key, title, defaultValue, true, validate, include)
	field.description = description
	field.placeholder = true
	field.singleChar = singleChar
	return field
}

func choiceField(key, title, defaultValue string, choices []wizardChoice) wizardField {
	return choiceFieldWithInclude(key, title, defaultValue, choices, nil)
}

func choiceFieldWithDescription(key, title, defaultValue, description string, choices []wizardChoice) wizardField {
	field := choiceFieldWithInclude(key, title, defaultValue, choices, nil)
	field.description = description
	return field
}

func choiceFieldWithInclude(key, title, defaultValue string, choices []wizardChoice, include func(map[string]string) bool) wizardField {
	return wizardField{
		key:          key,
		title:        title,
		kind:         wizardFieldChoice,
		defaultValue: defaultValue,
		required:     true,
		choices:      choices,
		include:      include,
	}
}

func validatePatternValue(value string) error {
	_, err := vanity.ParsePattern("pattern:" + strings.TrimSpace(value))
	return err
}

func validateTronPrefixValue(value string) error {
	_, err := vanity.ParseTronPattern("prefix:" + strings.TrimSpace(value))
	return err
}

func validateTronSuffixValue(value string) error {
	_, err := vanity.ParseTronPattern("suffix:" + strings.TrimSpace(value))
	return err
}

func validateLeadingHex(value string) error {
	_, err := vanity.ParsePattern("leading:" + strings.TrimSpace(value) + ":1")
	return err
}

func validateLeadingCount(value string) error {
	_, err := vanity.ParsePattern("leading:0:" + strings.TrimSpace(value))
	return err
}

func customDurationField(key, title, parentKey string) wizardField {
	return textFieldWithInclude(key, title, "", true, validateDuration, valueIs(parentKey, "custom"))
}

func validateWizardField(field wizardField, value string) error {
	if field.required && value == "" {
		return fmt.Errorf("%s为必填项", field.title)
	}
	if value != "" && field.validate != nil {
		if err := field.validate(value); err != nil {
			return fmt.Errorf("无效的%s：%w", strings.ToLower(field.title), err)
		}
	}
	return nil
}

func validateDuration(value string) error {
	duration, err := time.ParseDuration(value)
	if err != nil {
		return err
	}
	if duration <= 0 {
		return fmt.Errorf("必须为正数")
	}
	return nil
}

func valueIs(key, want string) func(map[string]string) bool {
	return func(values map[string]string) bool {
		return values[key] == want
	}
}

func wizardArgsForMode(mode string, values map[string]string) ([]string, error) {
	switch mode {
	case "generate":
		pattern, err := resolveWizardPattern(values)
		if err != nil {
			return nil, err
		}
		args := []string{"generate", "--pattern", pattern}
		args = appendDeviceArgs(args, values, true)
		return args, nil
	case "generate_tron":
		pattern, err := resolveWizardTronPattern(values)
		if err != nil {
			return nil, err
		}
		args := []string{"generate-tron", "--pattern", pattern}
		args = appendDeviceArgs(args, values, true)
		return args, nil
	case "bench":
		args := []string{"bench"}
		args = appendDeviceArgs(args, values, false)
		args = append(args,
			"--duration", resolveCustom(values, "duration", "duration_custom", "10s"),
			"--progress-interval", "1000",
		)
		return args, nil
	default:
		return nil, fmt.Errorf("不支持的向导模式 %q", mode)
	}
}

func resolveWizardTronPattern(values map[string]string) (string, error) {
	if raw := strings.TrimSpace(values["pattern"]); raw != "" {
		pattern, err := vanity.ParseTronPattern(raw)
		if err != nil {
			return "", err
		}
		return pattern.String(), nil
	}

	var raw string
	switch valueOrDefault(values, "tron_mode", "prefix") {
	case "suffix":
		raw = "suffix:" + strings.TrimSpace(valueOrDefault(values, "tron_suffix_value", "xyz"))
	default:
		raw = "prefix:" + strings.TrimSpace(valueOrDefault(values, "tron_prefix_value", "ABC"))
	}
	pattern, err := vanity.ParseTronPattern(raw)
	if err != nil {
		return "", err
	}
	return pattern.String(), nil
}

func resolveWizardPattern(values map[string]string) (string, error) {
	if raw := strings.TrimSpace(values["pattern"]); raw != "" {
		pattern, err := vanity.ParsePattern(raw)
		if err != nil {
			return "", err
		}
		return pattern.String(), nil
	}

	var raw string
	switch valueOrDefault(values, "pattern_format", "leading") {
	case "pattern":
		raw = "pattern:" + strings.TrimSpace(valueOrDefault(values, "pattern_value", "deadXXXXbeef"))
	case "leading":
		raw = "leading:" +
			strings.TrimSpace(valueOrDefault(values, "pattern_leading_hex", "0")) +
			":" +
			strings.TrimSpace(valueOrDefault(values, "pattern_leading_count", "10"))
	default:
		return "", fmt.Errorf("不支持的模式类型 %q", values["pattern_format"])
	}

	pattern, err := vanity.ParsePattern(raw)
	if err != nil {
		return "", err
	}
	return pattern.String(), nil
}

func appendDeviceArgs(args []string, values map[string]string, allowSelect bool) []string {
	switch valueOrDefault(values, "devices", "all") {
	case "select":
		if allowSelect {
			return append(args, "--select-gpu")
		}
		return append(args, "--devices", "all")
	case "custom":
		return append(args, "--devices", strings.TrimSpace(values["device_ids"]))
	default:
		return append(args, "--devices", "all")
	}
}

func resolveCustom(values map[string]string, key, customKey, defaultValue string) string {
	value := valueOrDefault(values, key, defaultValue)
	if value == "custom" {
		return strings.TrimSpace(values[customKey])
	}
	return value
}

func valueOrDefault(values map[string]string, key, defaultValue string) string {
	if value, ok := values[key]; ok {
		return value
	}
	return defaultValue
}

func displayWizardValue(field wizardField, value string) string {
	if field.kind == wizardFieldChoice {
		for _, choice := range field.choices {
			if choice.key == value {
				return choice.label
			}
		}
	}
	return value
}

func repeatedLeadingPreview(leading, countRaw string) string {
	count, err := strconv.Atoi(strings.TrimSpace(countRaw))
	if err != nil || count <= 0 {
		count = 1
	}
	if count > 8 {
		count = 8
	}
	if leading == "" {
		leading = "0"
	}
	return strings.Repeat(leading[:1], count)
}

func wizardModeLabel(key string) string {
	model := newWizardModel()
	for _, mode := range model.modes {
		if mode.key == key {
			return mode.label
		}
	}
	return key
}

func modeIndex(modes []wizardMode, key string) int {
	for i, mode := range modes {
		if mode.key == key {
			return i
		}
	}
	return 0
}

func trimLastRune(value string) string {
	if value == "" {
		return ""
	}
	runes := []rune(value)
	return string(runes[:len(runes)-1])
}

func truncateWizard(value string, width int) string {
	if width <= 0 || len(value) <= width {
		return value
	}
	if width <= 3 {
		return value[:width]
	}
	return value[:width-3] + "..."
}
