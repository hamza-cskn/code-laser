internal static class Program
{
    private static int Target(int value)
    {
        return Helpers.Leaf(value);
    }

    private static void Main() { _ = Target(1); }
}
