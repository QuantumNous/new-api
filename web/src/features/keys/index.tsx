/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { ApiKeysDialogs } from './components/api-keys-dialogs'
import { ApiKeysPrimaryButtons } from './components/api-keys-primary-buttons'
import { ApiKeysProvider } from './components/api-keys-provider'
import { ApiKeysTable } from './components/api-keys-table'
import { SharedApiKeysTable } from './components/shared-api-keys-table'

export function ApiKeys() {
  const { t } = useTranslation()
  const [tab, setTab] = useState<'mine' | 'shared'>('mine')
  return (
    <ApiKeysProvider>
      <SectionPageLayout fixedContent>
        <SectionPageLayout.Title>{t('API Keys')}</SectionPageLayout.Title>
        <SectionPageLayout.Actions>
          <ApiKeysPrimaryButtons />
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>
          <Tabs
            value={tab}
            onValueChange={(value) => setTab(value as 'mine' | 'shared')}
            className='flex h-full min-h-0 flex-col gap-4'
          >
            <TabsList className='shrink-0'>
              <TabsTrigger value='mine'>{t('My API Keys')}</TabsTrigger>
              <TabsTrigger value='shared'>{t('Shared with me')}</TabsTrigger>
            </TabsList>
            <TabsContent value='mine' className='min-h-0 flex-1'>
              <ApiKeysTable />
            </TabsContent>
            <TabsContent value='shared' className='min-h-0 flex-1'>
              <SharedApiKeysTable />
            </TabsContent>
          </Tabs>
        </SectionPageLayout.Content>
      </SectionPageLayout>

      <ApiKeysDialogs />
    </ApiKeysProvider>
  )
}
