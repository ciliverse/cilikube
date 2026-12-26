import { useQuery } from '@tanstack/react-query'
import { Puzzle } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { usePlugins } from '@/lib/usePlugins'
import { pluginTitle } from '@/lib/plugins'
import { EMPTY_NAV_POLICY, getMyNavPolicy, type NavPolicy } from '@/api/nav'
import { useAuth } from '@/store/auth'
import {
  allNavGroups,
  migrateNavGroupIds,
  navGroupsForSection,
  type NavGroup,
  type NavItem,
  type NavSectionId,
} from './definitions'
import { applyNavPrefs, useNavPrefs, type NavPrefs } from './prefs'

export type NavModel = {
  /**
   * Everything this user is allowed to see, across all sections, before their
   * personal hiding is applied — this is the menu the customizer offers.
   */
  authorized: NavGroup[]
  /** What the sidebar renders for the current section. */
  visible: NavGroup[]
  prefs: NavPrefs
  policy: NavPolicy
}

/** Drop the sidebar entries an admin has hidden for this user's roles. */
export function applyPolicy(groups: NavGroup[], policy: NavPolicy): NavGroup[] {
  const hiddenGroups = new Set(migrateNavGroupIds(policy.hidden_groups))
  const hiddenItems = new Set(policy.hidden_items)
  return groups
    .filter((group) => !hiddenGroups.has(group.titleKey))
    .map((group) => ({ ...group, items: group.items.filter((item) => !hiddenItems.has(item.to)) }))
    .filter((group) => group.items.length > 0)
}

/**
 * Resolves the sidebar in three layers, narrowest first:
 * role permissions (the real gate) → the admin's per-role menu policy →
 * the user's personal order and hiding.
 */
export function useNavModel(section: NavSectionId): NavModel {
  const { user, isAuthenticated, checkPermission, isViewerOnly, isAdmin } = useAuth()
  const prefs = useNavPrefs()

  const policyQ = useQuery({
    queryKey: ['nav-policy', user?.id ?? user?.username],
    queryFn: getMyNavPolicy,
    enabled: isAuthenticated,
    staleTime: 60_000,
  })
  const policy = policyQ.data ?? EMPTY_NAV_POLICY

  const { i18n } = useTranslation()
  const pluginsQ = usePlugins()
  const pluginGroup: NavGroup = {
    titleKey: 'nav.plugins',
    icon: Puzzle,
    items: pluginsQ.items.map(
      (plugin): NavItem => ({
        to: `/plugins/${plugin.id}`,
        labelKey: 'plugin.' + plugin.id,
        label: pluginTitle(plugin, i18n.language),
        icon: Puzzle,
      }),
    ),
  }

  const permitted = (groups: NavGroup[]): NavGroup[] =>
    groups
      .map((group) => ({
        ...group,
        items: group.items.filter((item) => {
          if (item.to.startsWith('/admin') || item.to === '/audit' || item.to === '/provision/rollouts') return isAdmin
          if (item.to === '/proxy') return !isViewerOnly
          if (item.resource) return checkPermission(item.resource, 'read')
          return true
        }),
      }))
      .filter((group) => group.items.length > 0)

  const authorize = (groups: NavGroup[]): NavGroup[] => applyPolicy(permitted(groups), policy)
  const withPlugins = (groups: NavGroup[], sectionId: NavSectionId) =>
    sectionId === 'console' && pluginGroup.items.length ? [...groups, pluginGroup] : groups

  return {
    authorized: policyQ.data ? authorize(withPlugins(allNavGroups, 'console')) : [],
    visible: applyNavPrefs(authorize(withPlugins(navGroupsForSection(section), section)), prefs),
    prefs,
    policy,
  }
}
