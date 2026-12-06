import React, { useEffect, useState } from 'react';
import { Card, Button } from '../../components/UIPrimitives';
import { getReviewAISettings, updateReviewAISettings } from '../../api/connectors';
import { ReviewAISettings } from '../AIProviders/types';
import { notify } from '../../utils/notify';

// The org's own soft preferences for review concurrency and timeout. The
// server always clamps them to the instance-wide ceiling (Settings → Storage →
// AI Review Performance), so an org can turn these down, never above it.
// They share /api/v1/aiconnectors/settings with the Helper model settings on
// the AI Providers page, so saving sends the helper fields back unchanged.
const ReviewPerformanceTab: React.FC = () => {
    const [settings, setSettings] = useState<ReviewAISettings | null>(null);
    const [isSaving, setIsSaving] = useState(false);
    const [saved, setSaved] = useState(false);

    useEffect(() => {
        getReviewAISettings()
            .then(setSettings)
            .catch((error: any) => notify.error(error?.message || 'Failed to load review performance settings'));
    }, []);

    const handleSave = async () => {
        if (!settings) return;
        setIsSaving(true);
        try {
            const updated = await updateReviewAISettings(
                settings.helper_enabled,
                settings.helper_mode,
                settings.preferred_max_concurrent_batches ?? null,
                settings.preferred_review_timeout_seconds ?? null
            );
            setSettings(updated);
            setSaved(true);
            setTimeout(() => setSaved(false), 3000);
        } catch (error: any) {
            notify.error(error?.message || 'Failed to save review performance settings');
        } finally {
            setIsSaving(false);
        }
    };

    if (!settings) {
        return (
            <div className="flex justify-center items-center p-12">
                <div className="w-8 h-8 border-2 border-indigo-500 border-t-transparent rounded-full animate-spin"></div>
            </div>
        );
    }

    const parse = (value: string) => (value === '' ? null : (parseInt(value, 10) || null));

    return (
        <Card
            title="Review Performance"
            badge={settings.effective_max_concurrent_batches ? `${settings.effective_max_concurrent_batches} concurrent batches` : undefined}
        >
            <div className="space-y-4">
                <p className="text-sm text-slate-400">
                    Optional. Leave blank to use the instance default. Your value is always clamped to what the instance allows - you can turn these down, never above the instance ceiling.
                </p>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                    <div>
                        <label htmlFor="preferred-concurrent-batches" className="block text-sm font-medium text-slate-300 mb-2">
                            Preferred concurrent batches
                        </label>
                        <input
                            id="preferred-concurrent-batches"
                            type="number"
                            min={1}
                            placeholder={settings.effective_max_concurrent_batches ? `Default: ${settings.effective_max_concurrent_batches}` : 'Instance default'}
                            value={settings.preferred_max_concurrent_batches ?? ''}
                            onChange={(e) => setSettings((prev) => prev && ({ ...prev, preferred_max_concurrent_batches: parse(e.target.value) }))}
                            className="w-full rounded-lg border border-slate-600 bg-slate-800 px-3 py-2 text-sm text-white"
                        />
                    </div>
                    <div>
                        <label htmlFor="preferred-review-timeout" className="block text-sm font-medium text-slate-300 mb-2">
                            Preferred review timeout (seconds)
                        </label>
                        <input
                            id="preferred-review-timeout"
                            type="number"
                            min={1}
                            placeholder={settings.effective_review_timeout_seconds ? `Default: ${settings.effective_review_timeout_seconds}` : 'Instance default'}
                            value={settings.preferred_review_timeout_seconds ?? ''}
                            onChange={(e) => setSettings((prev) => prev && ({ ...prev, preferred_review_timeout_seconds: parse(e.target.value) }))}
                            className="w-full rounded-lg border border-slate-600 bg-slate-800 px-3 py-2 text-sm text-white"
                        />
                    </div>
                </div>
                <div className="flex items-center gap-3">
                    <Button variant="primary" size="sm" onClick={handleSave} disabled={isSaving}>
                        Save Performance Settings
                    </Button>
                    {saved && <span className="text-sm text-emerald-400">Saved</span>}
                </div>
            </div>
        </Card>
    );
};

export default ReviewPerformanceTab;
