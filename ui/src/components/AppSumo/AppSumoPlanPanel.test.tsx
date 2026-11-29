import React from 'react';
import { render, screen, fireEvent } from '@testing-library/react';
import '@testing-library/jest-dom';
import AppSumoPlanPanel from './AppSumoPlanPanel';

const mockNavigate = jest.fn();
jest.mock('react-router-dom', () => ({ useNavigate: () => mockNavigate }));
jest.mock('../../hooks/useOrgContext', () => ({ useOrgContext: () => ({ currentOrgId: 1525 }) }));

const mockLicQuery = jest.fn();
jest.mock('../../api/appsumo', () => ({
    ...jest.requireActual('../../api/appsumo'),
    useAppSumoOrgLicenseQuery: (...args: unknown[]) => mockLicQuery(...args),
}));

const lic = (over: Record<string, unknown> = {}) => ({
    linked: true,
    tier: 1,
    plan_code: 'appsumo_t1',
    status: 'active',
    change_plan_url: 'https://appsumo.com/licensing/x/change_plan/',
    managed_allowance_granted: true,
    appsumo_managed_loc_allowance: 30000,
    appsumo_managed_loc_remaining: 29876,
    ...over,
});

const usage = { used: 124, limit: 100000, resetAt: '2026-12-01T00:00:00Z' };

function setup(props: Partial<React.ComponentProps<typeof AppSumoPlanPanel>> = {}) {
    const onRetryUsage = jest.fn();
    render(<AppSumoPlanPanel planCode="appsumo_t1" usage={usage} onRetryUsage={onRetryUsage} {...props} />);
    return { onRetryUsage };
}

describe('AppSumoPlanPanel', () => {
    it('shows the monthly cap and the free allowance as two separate meters', () => {
        mockLicQuery.mockReturnValue({ data: lic(), isError: false, refetch: jest.fn() });
        setup();
        expect(screen.getByText('AppSumo Tier 1')).toBeInTheDocument();
        expect(screen.getByText(/100K reviewed LOC per month/)).toBeInTheDocument();
        expect(screen.getByTestId('appsumo-monthly-meter')).toHaveTextContent(`124 / ${(100000).toLocaleString()} LOC (0%)`);
        expect(screen.getByTestId('appsumo-allowance-meter')).toHaveTextContent(`${(29876).toLocaleString()} of ${(30000).toLocaleString()} LOC left`);
        expect(screen.getByText('One-time')).toBeInTheDocument();
        expect(screen.queryByText(/used up/i)).not.toBeInTheDocument();
    });

    it('never shows 0 / 0 while usage is loading', () => {
        mockLicQuery.mockReturnValue({ data: undefined, isError: false, refetch: jest.fn() });
        setup({ usage: null });
        expect(screen.getAllByTestId('appsumo-meter-loading')).toHaveLength(2);
        expect(screen.queryByText(/0 \/ 0/)).not.toBeInTheDocument();
        expect(screen.queryByText(/used up/i)).not.toBeInTheDocument();
    });

    it('shows retry controls when loading fails', () => {
        const refetch = jest.fn();
        mockLicQuery.mockReturnValue({ data: undefined, isError: true, refetch });
        const { onRetryUsage } = setup({ usage: null, usageError: 'boom' });
        const errors = screen.getAllByTestId('appsumo-load-error');
        expect(errors).toHaveLength(2);
        fireEvent.click(errors[0].querySelector('button')!);
        fireEvent.click(errors[1].querySelector('button')!);
        expect(onRetryUsage).toHaveBeenCalled();
        expect(refetch).toHaveBeenCalled();
    });

    it('says used up only when the allowance really is 0', () => {
        mockLicQuery.mockReturnValue({ data: lic({ appsumo_managed_loc_remaining: 0 }), isError: false, refetch: jest.fn() });
        setup();
        expect(screen.getByText('Used up')).toBeInTheDocument();
        expect(screen.getByText(/now run on your own AI key/)).toBeInTheDocument();
    });

    it('opens the AppSumo change-plan link', () => {
        mockLicQuery.mockReturnValue({ data: lic(), isError: false, refetch: jest.fn() });
        const open = jest.spyOn(window, 'open').mockImplementation(() => null);
        setup();
        fireEvent.click(screen.getByText('Change tier on AppSumo'));
        expect(open).toHaveBeenCalledWith('https://appsumo.com/licensing/x/change_plan/', '_blank', 'noopener,noreferrer');
        open.mockRestore();
    });
});
