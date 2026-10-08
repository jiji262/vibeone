package clients

import (
	"bytes"
	"slices"
	"strings"

	"cursor/internal/usage/overlay"
)

// codexUnmerger 在 live 上做字段级恢复的编辑计划:撤掉我方值,放回移走与改写掉的原字节。
// revert 时冲突项(用户或第三方改过的受管项)也换回原字节,不再记为冲突。
type codexUnmerger struct {
	doc       codexDoc
	owned     codexOwnedState
	owner     codexOwnership
	revert    bool
	edits     []byteEdit
	conflicts []string
	rootText  []byte
	tailText  []byte
}

// unmergeCodexConfig 返回字段级恢复结果与冲突项。规则(冲突即 live 在同一位置有不是我方、也不同于原文的值):
//   - 根部受管键:仍是我方值的原位换回原行(原来没有就删掉);用户改过的保留并记冲突,值与原行相同则不算;
//     被删掉的补回原行。
//   - 移走的根键与表:live 同一组(同首段键;[model_providers.custom] 及子表算一组)里没有用户的内容时
//     放回(根键补在根部末尾,表追加到文末),有则保留用户的、原字节作废记冲突。
//   - 我方 [model_providers.custom] 整张撤掉。
//
// revert 时冲突项一律按「我方值」处理:受管键换回原行(原来没有就删),用户那一组撤掉、放回原字节。
func unmergeCodexConfig(doc codexDoc, owned codexOwnedState, revert bool) ([]byte, []string) {
	unmerger := &codexUnmerger{doc: doc, owned: owned, owner: owned.ownership(), revert: revert}
	unmerger.restoreManagedRoot()
	unmerger.restoreNeutralizedRoot()
	unmerger.restoreSections()
	unmerger.placeInsertions()
	return applyByteEdits(doc.data, unmerger.edits), unmerger.conflicts
}

func (u *codexUnmerger) restoreManagedRoot() {
	for _, key := range codexManagedRootKeys {
		field, present := u.doc.rootField(key)
		original, recorded := u.owned.Root[key]
		switch {
		case !present:
			if recorded {
				u.rootText = append(u.rootText, withTrailingNewline(original)...)
			}
		case u.ownsManaged(key) || (u.revert && !sameRootValue(field, original, recorded)):
			text := []byte(nil)
			if recorded {
				text = withTrailingNewline(original)
			}
			u.edits = append(u.edits, byteEdit{start: field.Start, end: field.End, text: text})
		case !sameRootValue(field, original, recorded):
			u.conflicts = append(u.conflicts, key)
		}
	}
}

// sameRootValue 判定 live 的根赋值与记下的原行取值相同(用户接管期间写回了原值,不算冲突)。
func sameRootValue(field overlay.TOMLAssignment, original string, recorded bool) bool {
	if !recorded {
		return false
	}
	doc, err := parseCodexDoc([]byte(original))
	if err != nil || len(doc.root) != 1 {
		return false
	}
	return slices.Equal(doc.root[0].Parts, field.Parts) && bytes.Equal(doc.root[0].Value, field.Value)
}

func (u *codexUnmerger) restoreNeutralizedRoot() {
	for _, key := range codexNeutralizedRootKeys {
		original, recorded := u.owned.Root[key]
		if !recorded {
			continue
		}
		if slices.Contains(codexNeutralizedTables, key) {
			// 根级点号写法的 features.* / tools.*:按键合并,live 里已有的键优先。
			present := rootPathsWithHead(u.doc.root, key)
			u.rootText = append(u.rootText, missingTOMLLines(original, present)...)
			continue
		}
		if u.groupPresent(key) && !u.revert {
			u.conflicts = append(u.conflicts, key)
			continue
		}
		u.removeGroup(key)
		u.rootText = append(u.rootText, withTrailingNewline(original)...)
	}
}

// removeGroup 撤掉 live 里首段键为 head 的根赋值与表(revert 时给原字节让位);没有则无事可做。
func (u *codexUnmerger) removeGroup(head string) {
	for _, field := range u.doc.root {
		if field.Parts[0] == head {
			u.edits = append(u.edits, byteEdit{start: field.Start, end: field.End})
		}
	}
	for _, section := range u.doc.sections {
		if section.header.Parts[0] == head {
			u.edits = append(u.edits, sectionRemoval(u.doc.data, section))
		}
	}
}

func (u *codexUnmerger) restoreSections() {
	u.removeOurProviderSections()
	customTaken := u.userCustomPresent()
	if customTaken && u.revert && u.customSetAside() {
		u.removeCustomSections()
		customTaken = false
	}
	for _, aside := range u.owned.Sections {
		custom, _ := codexSectionKind(aside.Path)
		if custom && customTaken {
			u.conflicts = append(u.conflicts, strings.Join(aside.Path, "."))
			continue
		}
		if section, ok := u.doc.table(aside.Path...); ok && !custom {
			u.unionIntoSection(section, aside)
			continue
		}
		u.tailText = append(append(u.tailText, '\n'), withTrailingNewline(aside.Raw)...)
	}
}

// unionIntoSection 用户接管期间重建了同名的 [features]/[tools] 表:把原表里用户没写的键补进这张表。
// 其余写法上的冲突(例如原文是点号键、live 里是表)交给结果校验,校验不过即整份回退。
func (u *codexUnmerger) unionIntoSection(section codexSection, aside codexSetAside) {
	lines := missingTOMLLines(aside.Raw, fieldPaths(section.fields))
	if len(lines) == 0 {
		return
	}
	if section.bodyEnd > 0 && u.doc.data[section.bodyEnd-1] != '\n' {
		lines = append([]byte{'\n'}, lines...)
	}
	u.edits = append(u.edits, byteEdit{start: section.bodyEnd, end: section.bodyEnd, text: lines})
}

// ownsManaged 是恢复时的受管键判据。disable_response_storage = true 不再要求我方表还在:
// 原文有这一行时条目必然记下了它(换回原行,值不变),没有时它只能是我方写的。
func (u *codexUnmerger) ownsManaged(key string) bool {
	if key == codexDisableStorageKey {
		field, ok := u.doc.rootField(key)
		return ok && string(field.Value) == "true"
	}
	return u.owner.ownsRootKey(u.doc, key)
}

// groupPresent 判定 live 里是否已有首段键为 head 的根赋值或表(用户接管期间加回来的)。
func (u *codexUnmerger) groupPresent(head string) bool {
	for _, field := range u.doc.root {
		if field.Parts[0] == head {
			return true
		}
	}
	for _, section := range u.doc.sections {
		if section.header.Parts[0] == head {
			return true
		}
	}
	return false
}

// removeOurProviderSections 撤掉我方 [model_providers.custom],连同挂在它下面的子表。
func (u *codexUnmerger) removeOurProviderSections() {
	if _, ok := u.doc.ourProviderTable(); ok {
		u.removeCustomSections()
	}
}

// removeCustomSections 撤掉 live 里 [model_providers.custom] 与其子表。
func (u *codexUnmerger) removeCustomSections() {
	for _, section := range u.doc.sections {
		if custom, _ := codexSectionKind(section.header.Parts); custom {
			u.edits = append(u.edits, sectionRemoval(u.doc.data, section))
		}
	}
}

// customSetAside 判定条目里记着接管前用户自己的 [model_providers.custom](或其子表)。
func (u *codexUnmerger) customSetAside() bool {
	return slices.ContainsFunc(u.owned.Sections, func(aside codexSetAside) bool {
		custom, _ := codexSectionKind(aside.Path)
		return custom
	})
}

// userCustomPresent 判定 live 里是否有用户的 [model_providers.custom] 或其子表:
// 我方表还在时,custom 下的一切都随我方表撤掉,不算用户的。
func (u *codexUnmerger) userCustomPresent() bool {
	if _, ours := u.doc.ourProviderTable(); ours {
		return false
	}
	for _, section := range u.doc.sections {
		if custom, _ := codexSectionKind(section.header.Parts); custom {
			return true
		}
	}
	return false
}

func (u *codexUnmerger) placeInsertions() {
	data := u.doc.data
	if len(u.rootText) > 0 {
		at, text := 0, u.rootText
		if len(u.doc.root) > 0 {
			last := u.doc.root[len(u.doc.root)-1]
			at = last.End
			if !u.rewrites(last) && data[at-1] != '\n' {
				text = append([]byte{'\n'}, text...)
			}
		}
		u.edits = append(u.edits, byteEdit{start: at, end: at, text: text})
	}
	if len(u.tailText) > 0 {
		text := u.tailText
		if len(data) > 0 && data[len(data)-1] != '\n' {
			text = append([]byte{'\n'}, text...)
		}
		u.edits = append(u.edits, byteEdit{start: len(data), end: len(data), text: text})
	}
}

// rewrites 判定某条根赋值被整行改写或删掉:改写结果自带行尾换行,删掉时前一行本就以换行结尾。
func (u *codexUnmerger) rewrites(field overlay.TOMLAssignment) bool {
	return slices.ContainsFunc(u.edits, func(edit byteEdit) bool {
		return edit.start == field.Start && edit.end == field.End
	})
}

func withTrailingNewline(raw string) []byte {
	if strings.HasSuffix(raw, "\n") {
		return []byte(raw)
	}
	return []byte(raw + "\n")
}
