//go:build linux

package tray

import (
	"fmt"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

const (
	sniPath     = dbus.ObjectPath("/StatusNotifierItem")
	menuPath    = dbus.ObjectPath("/MenuBar")
	sniIface    = "org.kde.StatusNotifierItem"
	menuIface   = "com.canonical.dbusmenu"
	watcherName = "org.kde.StatusNotifierWatcher"
	watcherPath = dbus.ObjectPath("/StatusNotifierWatcher")
)

type tooltip struct {
	IconName    string
	IconPixmap  []pixmap
	Title       string
	Description string
}

type sniItem struct {
	opts Options
}

func (s *sniItem) activate() {
	if s.opts.OnActivate != nil {
		s.opts.OnActivate()
	}
}

func (s *sniItem) Activate(x, y int32) *dbus.Error {
	s.activate()
	return nil
}

func (s *sniItem) SecondaryActivate(x, y int32) *dbus.Error {
	s.activate()
	return nil
}

func (s *sniItem) ContextMenu(x, y int32) *dbus.Error {
	return nil
}

func (s *sniItem) Scroll(delta int32, orientation string) *dbus.Error {
	return nil
}

func (s *sniItem) ProvideXdgActivationToken(token string) *dbus.Error {
	return nil
}

type menuNode struct {
	ID       int32
	Props    map[string]dbus.Variant
	Children []dbus.Variant
}

type groupProps struct {
	ID    int32
	Props map[string]dbus.Variant
}

type menuEvent struct {
	ID        int32
	EventID   string
	Data      dbus.Variant
	Timestamp uint32
}

type dbusMenu struct {
	opts Options
}

const (
	itemOpen int32 = 1
	itemQuit int32 = 2
)

func (m *dbusMenu) labels() map[int32]string {
	return map[int32]string{
		itemOpen: "Open steno",
		itemQuit: "Quit steno",
	}
}

func (m *dbusMenu) node(id int32) menuNode {
	switch id {
	case 0:
		open := m.node(itemOpen)
		quit := m.node(itemQuit)
		return menuNode{
			ID:    0,
			Props: map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")},
			Children: []dbus.Variant{
				dbus.MakeVariant(open),
				dbus.MakeVariant(quit),
			},
		}
	case itemOpen, itemQuit:
		label := m.labels()[id]
		return menuNode{
			ID: id,
			Props: map[string]dbus.Variant{
				"label":   dbus.MakeVariant(label),
				"enabled": dbus.MakeVariant(true),
				"visible": dbus.MakeVariant(true),
			},
		}
	default:
		return menuNode{ID: id}
	}
}

func (m *dbusMenu) GetLayout(parentID, recursionDepth int32, propertyNames []string) (uint32, menuNode, *dbus.Error) {
	return 1, m.node(parentID), nil
}

func (m *dbusMenu) GetGroupProperties(ids []int32, propertyNames []string) ([]groupProps, *dbus.Error) {
	if len(ids) == 0 {
		ids = []int32{0, itemOpen, itemQuit}
	}
	out := make([]groupProps, 0, len(ids))
	for _, id := range ids {
		n := m.node(id)
		out = append(out, groupProps{ID: id, Props: n.Props})
	}
	return out, nil
}

func (m *dbusMenu) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	n := m.node(id)
	if v, ok := n.Props[name]; ok {
		return v, nil
	}
	return dbus.Variant{}, dbus.NewError("org.freedesktop.DBus.Error.InvalidArgs", []any{"unknown property"})
}

func (m *dbusMenu) AboutToShow(id int32) (bool, *dbus.Error) {
	return false, nil
}

func (m *dbusMenu) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}

func (m *dbusMenu) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	if eventID != "clicked" {
		return nil
	}
	switch id {
	case itemOpen:
		if m.opts.OnActivate != nil {
			m.opts.OnActivate()
		}
	case itemQuit:
		if m.opts.OnQuit != nil {
			m.opts.OnQuit()
		}
	}
	return nil
}

func (m *dbusMenu) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	var errors []int32
	for _, e := range events {
		if err := m.Event(e.ID, e.EventID, e.Data, e.Timestamp); err != nil {
			errors = append(errors, e.ID)
		}
	}
	return errors, nil
}

// Start exports the StatusNotifierItem and its DBusMenu and registers with
// the running org.kde.StatusNotifierWatcher.
func Start(opts Options) (func(), error) {
	if opts.Id == "" {
		opts.Id = "steno"
	}
	if opts.Title == "" {
		opts.Title = opts.Id
	}
	conn, err := dbus.SessionBusPrivate()
	if err != nil {
		return nil, err
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		return nil, err
	}

	names := conn.Names()
	if len(names) == 0 {
		_ = conn.Close()
		return nil, fmt.Errorf("tray: session bus gave no unique name")
	}
	busName := names[0]

	pixmaps := loadPixmaps()
	item := &sniItem{opts: opts}
	menu := &dbusMenu{opts: opts}

	sniProps := prop.Map{
		sniIface: {
			"Category":            {Value: "ApplicationStatus", Emit: prop.EmitConst},
			"Id":                  {Value: opts.Id, Emit: prop.EmitConst},
			"Title":               {Value: opts.Title, Emit: prop.EmitConst},
			"Status":              {Value: "Active", Emit: prop.EmitFalse},
			"WindowId":            {Value: int32(0), Emit: prop.EmitConst},
			"IconName":            {Value: "", Emit: prop.EmitConst},
			"IconPixmap":          {Value: pixmaps, Emit: prop.EmitConst},
			"OverlayIconName":     {Value: "", Emit: prop.EmitConst},
			"OverlayIconPixmap":   {Value: []pixmap{}, Emit: prop.EmitConst},
			"AttentionIconName":   {Value: "", Emit: prop.EmitConst},
			"AttentionIconPixmap": {Value: []pixmap{}, Emit: prop.EmitConst},
			"AttentionMovieName":  {Value: "", Emit: prop.EmitConst},
			"ToolTip": {
				Value: tooltip{Title: opts.Title, Description: opts.Description, IconPixmap: pixmaps},
				Emit:  prop.EmitConst,
			},
			"ItemIsMenu":    {Value: false, Emit: prop.EmitConst},
			"Menu":          {Value: menuPath, Emit: prop.EmitConst},
			"IconThemePath": {Value: "", Emit: prop.EmitConst},
		},
	}
	menuProps := prop.Map{
		menuIface: {
			"Version":       {Value: uint32(3), Emit: prop.EmitConst},
			"TextDirection": {Value: "ltr", Emit: prop.EmitConst},
			"Status":        {Value: "normal", Emit: prop.EmitFalse},
			"IconThemePath": {Value: []string{}, Emit: prop.EmitConst},
		},
	}
	if _, err := prop.Export(conn, sniPath, sniProps); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Export(item, sniPath, sniIface); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := prop.Export(conn, menuPath, menuProps); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.Export(menu, menuPath, menuIface); err != nil {
		_ = conn.Close()
		return nil, err
	}

	var stopOnce sync.Once
	stopCh := make(chan struct{})
	register := func() error {
		watcher := conn.Object(watcherName, watcherPath)
		return watcher.Call(watcherName+".RegisterStatusNotifierItem", 0, busName+"/StatusNotifierItem").Err
	}
	if err := register(); err != nil {
		// The watcher may start after the app (login race). Retry while alive.
		go func() {
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-stopCh:
					return
				case <-ticker.C:
					if err := register(); err == nil {
						return
					}
				}
			}
		}()
	}
	stop := func() {
		stopOnce.Do(func() {
			close(stopCh)
			_ = conn.Close()
		})
	}
	return stop, nil
}
