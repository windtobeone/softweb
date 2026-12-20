// SoftWeb Admin Declarative Event Wiring (Zero Inline Handlers for Strict CSP)

function bindAdminEvents() {
  // 1. Global click delegation for all static and dynamically rendered controls
  document.addEventListener('click', (e) => {
    const pkgWrap = document.getElementById('packageFilterSearchWrap');
    const pkgDrop = document.getElementById('packageSoftwareDropdown');
    if (pkgDrop && pkgWrap && !pkgWrap.contains(e.target)) {
      pkgDrop.style.display = 'none';
    }

    const tabBtn = e.target.closest('#adminTabs .tab-btn[data-tab]');
    if (tabBtn) {
      switchTab(tabBtn.dataset.tab, tabBtn);
      return;
    }

    const cfgSubBtn = e.target.closest('[data-config-sub]');
    if (cfgSubBtn) {
      switchConfigSubTab(cfgSubBtn.dataset.configSub);
      return;
    }

    const logSubBtn = e.target.closest('[data-log-sub]');
    if (logSubBtn) {
      switchLogSubTab(logSubBtn.dataset.logSub);
      return;
    }

    const closeModalBtn = e.target.closest('[data-close-modal]');
    if (closeModalBtn) {
      closeModal(closeModalBtn.dataset.closeModal);
      return;
    }

    const srcCard = e.target.closest('.catalog-src-card[data-source]');
    if (srcCard) {
      toggleCatalogSourceCard(srcCard.dataset.source);
      return;
    }

    const syncBtn = e.target.closest('[data-sync-action]');
    if (syncBtn) {
      const action = syncBtn.dataset.syncAction;
      const swId = syncBtn.dataset.softwareId || '';
      if (!swId) return;
      if (action === 'sub') toggleSyncSubscription(swId, true);
      else if (action === 'unsub') toggleSyncSubscription(swId, false);
      else if (action === 'trigger') triggerManualSync(swId);
      else if (action === 'error') openSyncErrorModal(swId);
      else if (action === 'pause') pauseSyncTask(swId);
      else if (action === 'resume') resumeSyncTask(swId);
      else if (action === 'cancel') cancelSyncTask(swId);
      return;
    }

    const ipEl = e.target.closest('[data-copy-ip]');
    if (ipEl) {
      const ip = ipEl.dataset.copyIp || '';
      if (ip) copySHA256(ip, ipEl, 'IP 地址');
      return;
    }

    const keepBtn = e.target.closest('[data-edit-keep-sub]');
    if (keepBtn) {
      editSubscriptionKeepVersions(keepBtn.dataset.editKeepSub);
      return;
    }

    const openUpBtn = e.target.closest('[data-open-upload-sw]');
    if (openUpBtn) {
      openUploadPackageModal(parseInt(openUpBtn.dataset.openUploadSw, 10));
      return;
    }

    const actionEl = e.target.closest('[data-action]');
    if (!actionEl) return;
    handleAdminDataAction(actionEl);
  });

  // 2. Global change delegation for dynamic table checkboxes & scan OS selects
  document.addEventListener('change', (e) => {
    const t = e.target;
    if (t.classList.contains('pkg-checkbox')) {
      updateSelectedPackageCount();
    } else if (t.classList.contains('scan-item-check')) {
      updateScanSelectedCount();
    } else if (t.classList.contains('scan-item-os')) {
      updateScanItemArch(t);
    } else if (t.classList.contains('sync-row-checkbox')) {
      handleSyncRowCheckboxChange(t);
    }
  });

  // 3. Static inputs, selects, file pickers & forms
  const on = (id, evt, fn) => {
    const el = document.getElementById(id);
    if (el) el.addEventListener(evt, fn);
  };

  on('adminSoftwareSearch', 'input', () => {
    toggleClearSearchBtn('adminSoftwareSearch', 'clearAdminSoftwareSearch');
    renderAdminSoftwareTable();
  });
  on('adminSoftwarePlatformFilter', 'change', renderAdminSoftwareTable);

  on('packageSoftwareSearch', 'focus', showPackageSoftwareSuggestions);
  on('packageSoftwareSearch', 'input', onPackageSoftwareSearchInput);
  on('selectAllPackagesCheckbox', 'change', (e) => toggleSelectAllPackages(e.currentTarget));

  on('syncSearchKeyword', 'input', () => {
    toggleClearSearchBtn('syncSearchKeyword', 'clearSyncSearchKeyword');
    debounceLoadSyncCatalog();
  });
  on('syncOSFilter', 'change', () => loadSyncCatalog(1));
  on('syncSourceFilter', 'change', () => loadSyncCatalog(1));
  on('syncMasterCheckbox', 'change', (e) => toggleAllSyncCheckboxes(e.currentTarget));

  on('downloadLogKeyword', 'input', debounceLoadDownloadLogs);
  on('syncLogKeyword', 'input', debounceLoadSyncLogs);
  on('syncLogStatusFilter', 'change', () => loadSyncLogs(1));

  on('cfgCronMode', 'change', onCronModeChange);
  on('cfgCronWeekday', 'change', syncCronFromUI);
  on('cfgCronHourStep', 'change', syncCronFromUI);
  on('cfgCronMinuteStep', 'change', syncCronFromUI);
  on('cfgCronHour', 'input', (e) => onCronTimePartInput(e.currentTarget, 23));
  on('cfgCronHour', 'blur', (e) => onCronTimePartBlur(e.currentTarget, 23));
  on('cfgCronMinute', 'input', (e) => onCronTimePartInput(e.currentTarget, 59));
  on('cfgCronMinute', 'blur', (e) => onCronTimePartBlur(e.currentTarget, 59));
  on('cfgSyncCron', 'input', updateCronHumanPreview);

  on('swFormIconFile', 'change', (e) => uploadSoftwareIcon(e.currentTarget));
  on('pkgNewSoftwareIconFile', 'change', (e) => uploadSoftwareIcon(e.currentTarget, 'pkgNewSoftwareIcon'));
  on('pkgFormFile', 'change', (e) => handleFileSelectionForPackage(e.currentTarget));
  on('pkgFormOS', 'change', (e) => updateArchOptionsForOS(e.currentTarget.value));
  on('editPkgOS', 'change', (e) => updateArchOptionsForOS(e.currentTarget.value, null, 'editPkgArch'));
  on('mergeTargetSelect', 'change', updateMergeTargetWarning);
  on('scanMasterCheck', 'change', (e) => toggleSelectAllScan(e.currentTarget));

  on('systemConfigForm', 'submit', saveSystemConfig);
  on('softwareForm', 'submit', saveSoftware);
  on('pkgUploadForm', 'submit', handlePackageUpload);
  on('editPackageForm', 'submit', submitEditPackage);
  on('mergeSoftwareForm', 'submit', submitMergeSoftware);
  on('categoryForm', 'submit', saveCategory);
  on('noticeForm', 'submit', saveNotice);
  on('changePasswordForm', 'submit', handleChangePassword);
}

function handleAdminDataAction(el) {
  const action = el.dataset.action;
  const idNum = parseInt(el.dataset.id || '0', 10);
  const arg = el.dataset.arg || '';

  switch (action) {
    case 'toggle-theme': toggleTheme(); break;
    case 'open-change-password': openChangePasswordModal(); break;
    case 'logout': handleLogout(); break;
    case 'load-stats': loadStats(); break;

    case 'clear-sw-search':
      clearSearchInputValue('adminSoftwareSearch', 'clearAdminSoftwareSearch', renderAdminSoftwareTable);
      break;
    case 'refresh-icons': refreshMissingIcons(); break;
    case 'cleanup-empty': cleanupEmptySoftwares(); break;
    case 'open-software-modal': openSoftwareModal(); break;
    case 'jump-sw-packages': jumpToSoftwarePackages(idNum); break;
    case 'open-upload-pkg': openUploadPackageModal(idNum || null); break;
    case 'open-merge-sw': openMergeSoftwareModal(idNum); break;
    case 'edit-sw': editSoftware(idNum); break;
    case 'delete-sw': deleteSoftware(idNum); break;
    case 'quick-create-cat': quickCreateCategoryInline(arg || 'swFormCategory'); break;

    case 'clear-pkg-filter': clearPackageSoftwareFilter(); break;
    case 'select-pkg-filter-sw': selectPackageFilterSoftware(idNum); break;
    case 'batch-delete-pkgs': batchDeleteSelectedPackages(); break;
    case 'open-scan-local': openScanLocalModal(); break;
    case 'edit-pkg': openEditPackageModal(idNum); break;
    case 'check-pkg': checkSinglePackageFile(idNum); break;
    case 'delete-pkg': deletePackage(idNum); break;
    case 'set-upload-mode': setUploadPackageMode(arg); break;
    case 'copy-edit-sha': copySHA256(document.getElementById('editPkgSha')?.value || '', el); break;

    case 'run-scan-local': runScanLocal(); break;
    case 'set-scan-filter': setScanFilter(arg); break;
    case 'submit-batch-import': submitBatchImport(); break;
    case 'run-health-check': runHealthCheck(); break;

    case 'open-cat-modal': openCategoryModal(); break;
    case 'edit-cat': editCategory(idNum); break;
    case 'delete-cat': deleteCategory(idNum); break;
    case 'open-notice-modal': openNoticeModal(); break;
    case 'edit-notice': editNotice(idNum); break;
    case 'delete-notice': deleteNotice(idNum); break;

    case 'toggle-active-tasks': toggleOnlyActiveTasksFilter(); break;
    case 'toggle-failed-tasks': toggleOnlyFailedTasksFilter(); break;
    case 'clear-sync-filters': clearSyncTaskFilters(); break;
    case 'trigger-manual-sync': triggerManualSync(); break;
    case 'clear-sync-search':
      clearSearchInputValue('syncSearchKeyword', 'clearSyncSearchKeyword', () => loadSyncCatalog(1));
      break;
    case 'pause-all-active': pauseAllActiveTasks(); break;
    case 'resume-all-active': resumeAllActiveTasks(); break;
    case 'retry-all-failed': retryAllFailedSyncTasks(); break;
    case 'clear-all-failed': clearAllFailedSyncTasks(); break;
    case 'reload-sync-catalog': loadSyncCatalog(1); break;
    case 'batch-trigger-sync': batchTriggerSelectedSync(); break;
    case 'batch-sub-sync': batchSubscribeSelectedSync(); break;
    case 'batch-pause-sync': batchPauseSelectedSync(); break;
    case 'batch-resume-sync': batchResumeSelectedSync(); break;
    case 'batch-cancel-sync': batchCancelSelectedSync(); break;
    case 'batch-retry-failed': batchRetrySelectedFailed(); break;
    case 'batch-clear-failed': batchClearSelectedFailed(); break;
    case 'clear-sync-selections': clearAllSyncSelections(); break;
    case 'change-sync-page': changeSyncPage(parseInt(arg || '0', 10)); break;
    case 'copy-sync-error': copySyncError(); break;
    case 'floating-sync-click': handleFloatingSyncWidgetClick(); break;

    case 'clear-dl-logs': clearDownloadLogsModal(); break;
    case 'reload-dl-logs': loadDownloadLogs(1); break;
    case 'change-dl-log-page': changeDownloadLogPage(parseInt(arg || '0', 10)); break;
    case 'clear-sync-logs': clearSyncLogsModal(); break;
    case 'reload-sync-logs': loadSyncLogs(1); break;
    case 'change-sync-log-page': changeSyncLogPage(parseInt(arg || '0', 10)); break;
    case 'show-sync-log-err': showDetailModal('同步任务异常完整明细', el.getAttribute('data-err') || ''); break;
    case 'trigger-notify-test': triggerNotificationTest(); break;
    case 'resume-catalog-live': resumeCatalogLivePolling(); break;
    case 'copy-catalog-inline-logs': copyCatalogSyncInlineLogs(); break;
    case 'clear-catalog-inline-logs': clearCatalogSyncLocalLogs(); break;
    case 'poll-catalog-logs': pollCatalogLogs(true); break;
    case 'reload-catalog-history': loadCatalogHistory(1); break;
    case 'change-catalog-history-page': changeCatalogHistoryPage(parseInt(arg || '0', 10)); break;
    case 'view-catalog-history': viewCatalogHistoryDetail(idNum); break;

    case 'open-catalog-modal': openCatalogRefreshModal(); break;
    case 'close-catalog-modal': closeCatalogRefreshModal(); break;
    case 'catalog-select-all': setCatalogModalSelectAll(true); break;
    case 'catalog-invert-select': toggleCatalogModalInvertSelection(); break;
    case 'catalog-select-none': setCatalogModalSelectAll(false); break;
    case 'copy-catalog-modal-logs': copyCatalogModalLogs(); break;
    case 'start-catalog-refresh': startCatalogRefreshFromModal(); break;
    case 'reload-system-config': loadSystemConfig(); break;
    default: break;
  }
}

