export const ZOOM_STEP = 10;
export const ZOOM_MIN = 50;
export const ZOOM_MAX = 200;
export const DRAG_THRESHOLD = 3;

export const clampZoom = (z: number) => Math.min(ZOOM_MAX, Math.max(ZOOM_MIN, z));
