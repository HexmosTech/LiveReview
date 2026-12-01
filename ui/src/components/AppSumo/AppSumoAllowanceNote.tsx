import React from 'react';
import { useOrgContext } from '../../hooks/useOrgContext';
import { isAppSumoPlanCode, useAppSumoOrgLicenseQuery } from '../../api/appsumo';

// Shown on the "LiveReview AI Model" connector for AppSumo orgs only: how much of the one-time free
// allowance on our model is left. Renders nothing for every other plan (and makes no request).
const AppSumoAllowanceNote: React.FC = () => {
    const { currentOrg, currentOrgId } = useOrgContext();
    const isAppSumo = isAppSumoPlanCode(currentOrg?.plan_type);
    const { data } = useAppSumoOrgLicenseQuery(isAppSumo, currentOrgId);
    if (!isAppSumo || !data?.managed_allowance_granted) return null;
    const remaining = data.appsumo_managed_loc_remaining;
    return remaining > 0 ? (
        <p className="text-sm text-slate-300">
            Free on your AppSumo plan: {remaining.toLocaleString()} of {data.appsumo_managed_loc_allowance.toLocaleString()} LOC left.
        </p>
    ) : (
        <p className="text-sm text-amber-300">Your free LOC on our model is used. Add your own AI key to keep reviewing.</p>
    );
};

export default AppSumoAllowanceNote;
