const { app, BrowserWindow, shell, dialog } = require('electron');
const path = require('node:path');
const { pathToFileURL } = require('node:url');

let server;
let window;
let quitting = false;
if (!app.requestSingleInstanceLock()) app.quit();
else {
  app.on('second-instance', () => { if (window) { if (window.isMinimized()) window.restore(); window.focus(); } });
  app.whenReady().then(async () => {
    try {
      const root = app.getAppPath();
      const { createServer } = await import(pathToFileURL(path.join(root, 'dist-server/app.js')).href);
      const dataDir = process.env.APERTURE_DATA_DIR || (app.isPackaged ? path.join(app.getPath('userData'), 'workspace') : path.join(root, '.data'));
      server = (await createServer({ dataDir, assetDir: path.join(root, 'dist') })).app;
      const address = await server.listen({ host: '127.0.0.1', port: Number(process.env.APERTURE_PORT || 4318) });
      window = new BrowserWindow({ width: 1440, height: 940, minWidth: 860, minHeight: 620, title: 'Aperture', backgroundColor: '#f7f8f7',
        webPreferences: { contextIsolation: true, nodeIntegration: false, sandbox: true } });
      window.webContents.setWindowOpenHandler(({ url }) => { if (/^https?:\/\//.test(url)) void shell.openExternal(url); return { action: 'deny' }; });
      window.webContents.on('will-navigate', (event, url) => { if (new URL(url).origin !== address) event.preventDefault(); });
      await window.loadURL(address);
    } catch (error) { dialog.showErrorBox('Aperture could not start', String(error.message || error)); app.quit(); }
  });
  app.on('window-all-closed', () => app.quit());
  app.on('before-quit', event => {
    if (quitting || !server) return;
    event.preventDefault(); quitting = true;
    server.close().finally(() => app.quit());
  });
}
