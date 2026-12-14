// Package kbdata holds data and Windows path detection shared by kbtweak and kbshops.
package kbdata

import "strings"

// Kinds are generic Russian names by building type, used for shops whose map hint
// is only the owner's name or is missing from the game texts.
var Kinds = []struct{ Key, Name string }{
	{"dragonfly_farm", "Ферма стрекоз"}, {"dwarffactory", "Мастерская гномов"}, {"dwarflab", "Лаборатория гномов"},
	{"dwarfhouse", "Дом гномов"}, {"petshop", "Зверинец"}, {"robberhouse", "Логово разбойников"},
	{"vikingship", "Корабль викингов"}, {"vikingtent", "Шатёр викингов"}, {"knighttent", "Рыцарский шатёр"},
	{"lighthouse", "Маяк"}, {"port_house", "Портовый дом"}, {"town_house", "Городской дом"}, {"village", "Деревенский дом"},
	{"witch", "Хижина ведьмы"}, {"wizard", "Башня мага"}, {"demon_tower", "Демоническая башня"}, {"demon", "Демоническое логово"},
	{"tomb", "Склеп"}, {"deadhouse", "Дом мертвецов"}, {"bones", "Костяное логово"}, {"cannibal", "Хижина людоедов"},
	{"orc", "Орочья хижина"}, {"lizard", "Хижина ящеров"}, {"karrah", "Логово каррахов"}, {"chaos", "Святилище хаоса"},
	{"waterlily", "Кувшинка"}, {"castle_frog", "Замок жаб"}, {"barbarian", "Дом варваров"}, {"elf", "Эльфийский дом"},
	{"temple", "Храм"}, {"church", "Церковь"}, {"tower", "Башня"}, {"castle", "Замок"}, {"house", "Дом"}, {"building", "Постройка"},
}

// KindKey returns the Kinds key matching an atom name, or "".
func KindKey(atom string) string {
	for _, k := range Kinds {
		if strings.Contains(atom, k.Key) {
			return k.Key
		}
	}
	return ""
}

// KindName returns the generic name for an atom, or the atom itself.
func KindName(atom string) string {
	k := KindKey(atom)
	for _, x := range Kinds {
		if x.Key == k {
			return x.Name
		}
	}
	return atom
}
