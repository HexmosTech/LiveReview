import React from 'react';
import { Button } from '../../components/UIPrimitives';

interface SettingsTabHeaderProps {
  title: string;
  description: React.ReactNode;
  hasUnsavedChanges: boolean;
  saving: boolean;
  saveDisabled?: boolean;
  onSave: () => void;
  saved?: boolean;
  actions?: React.ReactNode;
}

/** Shared settings tab header with a right-aligned Save button that highlights on unsaved changes. */
const SettingsTabHeader: React.FC<SettingsTabHeaderProps> = ({
  title,
  description,
  hasUnsavedChanges,
  saving,
  saveDisabled,
  onSave,
  saved,
  actions,
}) => (
  <div className="space-y-3">
    <div className="flex flex-wrap items-center justify-between gap-4 min-h-[2.625rem]">
      <h2 className="text-xl font-semibold text-white">{title}</h2>
      <div className="flex items-center gap-3 shrink-0">
        {saved && !hasUnsavedChanges && <span className="text-xs text-green-400">Saved</span>}
        {actions}
        <Button
          type="button"
          variant={hasUnsavedChanges || saving ? 'primary' : 'outline'}
          size="md"
          className={
            hasUnsavedChanges || saving
              ? 'min-w-[5.75rem] border border-blue-600'
              : 'min-w-[5.75rem]'
          }
          onClick={onSave}
          disabled={saving || saveDisabled || !hasUnsavedChanges}
        >
          {saving ? 'Saving...' : 'Save'}
        </Button>
      </div>
    </div>
    {description}
  </div>
);

export default SettingsTabHeader;
