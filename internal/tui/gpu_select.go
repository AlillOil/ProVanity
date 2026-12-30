package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/woomai/provanity/internal/gpu"
)

type gpuSelectModel struct {
	devices  []gpu.Device
	cursor   int
	selected map[int]bool
	width    int
	status   string
	canceled bool
}

func RunGPUSelect(devices []gpu.Device) ([]int, error) {
	if len(devices) == 0 {
		return nil, fmt.Errorf("未报告任何 GPU 设备")
	}

	selected := make(map[int]bool, len(devices))
	for _, device := range devices {
		selected[device.ID] = true
	}
	model := gpuSelectModel{
		devices:  devices,
		selected: selected,
		status:   "空格切换 · 回车开始",
	}

	finalModel, err := tea.NewProgram(model).Run()
	if err != nil {
		return nil, err
	}
	final := finalModel.(gpuSelectModel)
	if final.canceled {
		return nil, fmt.Errorf("已取消 GPU 选择")
	}

	ids := make([]int, 0, len(final.devices))
	for _, device := range final.devices {
		if final.selected[device.ID] {
			ids = append(ids, device.ID)
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("未选择任何 GPU 设备")
	}
	return ids, nil
}

func (m gpuSelectModel) Init() tea.Cmd {
	return nil
}

func (m gpuSelectModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc":
			m.canceled = true
			return m, tea.Quit
		case "up":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down":
			if m.cursor < len(m.devices)-1 {
				m.cursor++
			}
		case " ":
			id := m.devices[m.cursor].ID
			m.selected[id] = !m.selected[id]
		case "a":
			selectAll := m.countSelected() != len(m.devices)
			for _, device := range m.devices {
				m.selected[device.ID] = selectAll
			}
		case "enter":
			if m.countSelected() == 0 {
				m.status = "请至少选择一块 GPU"
				return m, nil
			}
			return m, tea.Quit
		}
	}
	return m, nil
}

func (m gpuSelectModel) View() string {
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
	b.WriteString(Panel("", Logo(), panelWidth, AccentColor()))
	b.WriteString("\n\n")

	var rows []string
	for i, device := range m.devices {
		cursor := "  "
		check := DimStyle.Render("[ ]")
		labelStyle := MutedStyle
		nameStyle := DimStyle
		if m.selected[device.ID] {
			check = GreenStyle.Render("[✓]")
			labelStyle = AccentStyle
			nameStyle = StrongStyle
		}
		if i == m.cursor {
			cursor = PinkStyle.Render("▸ ")
			labelStyle = TealStyle
			nameStyle = StrongStyle.Bold(true)
		}
		row := cursor + check + " " + labelStyle.Render(fmt.Sprintf("GPU%d", device.ID)) + "  " + nameStyle.Render(device.Name)
		rows = append(rows, row)
	}
	body := strings.Join(rows, "\n")
	b.WriteString(Panel("选择 GPU", body, panelWidth, AccentColor()))
	b.WriteString("\n\n")

	if m.status != "" {
		b.WriteString("  ")
		b.WriteString(MutedStyle.Render(m.status))
		b.WriteString("\n\n")
	}
	b.WriteString("  ")
	b.WriteString(HelpBar(
		HelpItem{Key: "↑↓", Desc: "移动"},
		HelpItem{Key: "space", Desc: "切换"},
		HelpItem{Key: "a", Desc: "全选/取消全选"},
		HelpItem{Key: "Enter", Desc: "开始"},
		HelpItem{Key: "q", Desc: "取消"},
	))
	b.WriteString("\n")
	return b.String()
}

func (m gpuSelectModel) countSelected() int {
	count := 0
	for _, selected := range m.selected {
		if selected {
			count++
		}
	}
	return count
}
