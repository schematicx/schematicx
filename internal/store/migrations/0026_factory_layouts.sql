-- The positions of a factory's stations and the shapes of its lines on the overview map, one document per factory.
CREATE TABLE factory_layouts (
    factory TEXT PRIMARY KEY,
    layout TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
