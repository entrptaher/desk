import numpy as np
import pygame as pg

PARTICLES = 6000
WIDTH, HEIGHT = 1664, 936

# Drag to pull the stars. Release to scatter them.
COLORS = [
    (44, 211, 255),
    (151, 102, 255),
    (255, 128, 54),
]


def orbit():
    rng = np.random.default_rng(71)
    arm = np.arange(PARTICLES) % 3
    radius = rng.uniform(0.07, 1, PARTICLES)
    angle = arm * (2 * np.pi / 3) - 4.8 * radius
    angle += rng.normal(0, 0.18, PARTICLES)
    orbit_size = radius + rng.normal(0, 0.042, PARTICLES)
    spin = 1.1 + 1.4 * (1 - radius)
    kick = rng.uniform(0.3, 1, PARTICLES)
    release = np.zeros(PARTICLES, dtype=complex)
    center, focus = 0.5 + 0.5j, 0.5 + 0.5j
    speed, squeeze, pressed = 0j, 0, False
    t, age = 0, 0
    pos = None
    while True:
        dt, mouse = yield pos
        t += dt
        if pressed and mouse is None:
            release = kick * np.exp(1j * phase) * (3.6 - 1.3j)
        pressed = mouse is not None
        speed += ((mouse if pressed else center) - focus) * 85 * dt
        speed *= np.exp(-12 * dt)
        focus += speed * dt
        squeeze += (int(pressed) - squeeze) * (1 - np.exp(-4 * dt))
        phase = angle + 1.42 * t + spin * (0.51 * np.sin(t) + 0.82 * squeeze)
        size = orbit_size * (1 - squeeze * (0.33 + 0.10 * radius))
        wave = size * np.exp(1j * phase)
        release *= np.exp(-3 * dt)
        if pressed:
            age = 0
        elif np.any(release):
            age += dt
            wave += release * age
        x = focus.real + 0.43 * wave.real
        y = focus.imag + 0.36 * wave.imag - 0.17 * wave.real
        pos = np.column_stack((x, y))


def star(color):
    x, y = np.mgrid[-5:6, -5:6]
    r = x * x + y * y
    glow = 0.72 * np.exp(-r / 1.39) + 0.034 * np.exp(-r / 12)
    pixels = (glow[:, :, None] * color).astype('uint8')
    return pg.surfarray.make_surface(pixels).convert()


def main():
    pg.display.init()
    pg.display.set_caption("Orbit")
    window = pg.display.set_mode((WIDTH, HEIGHT), pg.RESIZABLE)
    pg.mouse.set_visible(False)
    palette = [star(c) for c in COLORS]
    points = [(palette[i % 3], pg.Rect(0, 0, 11, 11), None, pg.BLEND_RGB_ADD)
              for i in range(PARTICLES)]
    field = orbit()
    next(field)
    clock = pg.time.Clock()
    trails = pg.Surface(window.get_size()).convert()
    warmup = 12
    while True:
        for event in pg.event.get():
            if event.type == pg.QUIT or (event.type == pg.KEYDOWN and event.key == pg.K_ESCAPE):
                pg.quit()
                return
        size = window.get_size()
        if trails.get_size() != size:
            trails = pg.Surface(size).convert()
        cursor = pg.mouse.get_pos()
        held = pg.mouse.get_pressed()[0]
        target = complex(*(np.array(cursor) / size)) if held else None
        dt = 1 / 60 if warmup else min(clock.tick(60) / 1000, 0.04)
        pos = field.send((dt, target))
        for point, xy in zip(points, (pos * size - 5).astype(int).tolist()):
            point[1].topleft = xy
        trails.fill((201, 201, 201), special_flags=pg.BLEND_RGB_MULT)
        trails.fill((3, 3, 3), special_flags=pg.BLEND_RGB_SUB)
        trails.blits(points, doreturn=False)
        if warmup:
            warmup -= 1
            continue
        window.fill((6, 8, 22))
        window.blit(trails, (0, 0), special_flags=pg.BLEND_RGB_ADD)
        blur = pg.transform.smoothscale(trails, (96, 54))
        window.blit(pg.transform.smoothscale(blur, size), (0, 0), special_flags=pg.BLEND_RGB_ADD)
        if pg.mouse.get_focused():
            pg.draw.circle(window, "white", cursor, 19 if held else 12, 2)
            pg.draw.circle(window, "white", cursor, 4)
        pg.display.flip()


if __name__ == "__main__":
    main()
